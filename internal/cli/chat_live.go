package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// runLiveChatSessionContext connects the shell to real Twitch chat: it loads
// stored credentials, validates the token and resolves the login it belongs
// to, then wires the transports and runs the UI.
func (r *runner) runLiveChatSessionContext(ctx context.Context, cfg config.Config, opts chatOptions, stdout, stderr io.Writer) (result exitCode) {
	status, err := r.applyAccountCredentials(ctx, &cfg, opts.account)
	if err != nil {
		fmt.Fprintf(stderr, "load credentials: %s\n", redactChatError(cfg, err))
		return exitLocalIO
	}
	logger, closeLog, ok := parse.OpenDebug(cfg, r.environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	logger.Log(ctx, "cli.chat.start",
		slog.Bool("mock", false),
		slog.Int("channel_count", len(cfg.Chat.DefaultChannels)),
	)
	channels, code := r.resolveLiveChatIdentityContext(ctx, &cfg, status, logger, stderr)
	if code != exitOK {
		return code
	}

	// One holder is shared by the IRC transport and every Helix client, so a
	// refresh reaches all of them rather than only the connection that
	// performed it. The logger learns each rotated token through it.
	holder := credentials.NewHolder(cfg.Twitch.TokenCredentials().Credential(), logger)
	capture, closeRecorder, err := r.openChatRecorder(ctx, opts.recordHistory, channels, automation.TransportIRC)
	if err != nil {
		fmt.Fprintf(stderr, "history recorder: %s\n", redactChatError(cfg, err))
		return exitLocalIO
	}
	defer func() {
		if err := closeRecorder(); err != nil {
			fmt.Fprintf(stderr, "history recorder: %s\n", redactChatError(cfg, err))
			result = exitLocalIO
		}
	}()
	client, err := r.newChatSource(ctx, cfg, holder, logger, status, capture)
	if err != nil {
		logger.Log(ctx, "cli.chat.failed", debuglog.Err("error", err))
		fmt.Fprintf(stderr, "start Twitch IRC chat: %s\n", redactChatError(cfg, err))
		return exitInternal
	}
	if opts.allowSend {
		var code exitCode
		if client, code = r.withAcknowledgedSends(ctx, client, cfg, status, newChatSessionLog(cfg, logger, stderr)); code != exitOK {
			return code
		}
	}
	options := r.newLiveClientOptionsWithHolder(cfg, holder)
	options.DebugLogger, options.Context, options.Recorder = logger, ctx, capture
	if err := r.runLiveChat(stdout, cfg, client, options); err != nil {
		logger.Log(ctx, "cli.chat.failed", debuglog.Err("error", err))
		fmt.Fprintf(stderr, "live chat: %s\n", redactChatError(cfg, err))
		return exitInternal
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", false))
	return exitOK
}

// resolveLiveChatIdentityContext validates the configured credentials and
// token and resolves the login IRC should authenticate as into cfg, printing
// any warnings along the way. It returns the parsed channel selection and
// exitOK when live chat can start; otherwise the caller exits with the code:
// exitUsage for an invalid channel, exitAuth for missing or rejected credentials.
func (r *runner) resolveLiveChatIdentityContext(ctx context.Context, cfg *config.Config, status credentials.Resolution, logger debuglog.Logger, stderr io.Writer) ([]twitch.Channel, exitCode) {
	channels, err := cfg.Chat.Channels()
	if err != nil {
		fmt.Fprintln(stderr, redactChatError(*cfg, err))
		return nil, exitUsage
	}
	if err := validateLiveChatConfig(*cfg); err != nil {
		fmt.Fprintln(stderr, redactChatError(*cfg, err))
		return nil, exitAuth
	}
	resolvedLogin, warning, err := validateLiveChatToken(ctx, *cfg, r.newLiveTokenValidator())
	if err != nil {
		logger.Log(ctx, "cli.chat.token_validation_failed", debuglog.Err("error", err))
		if hint := credentialPrecedenceHint(status); hint != "" {
			err = fmt.Errorf("%w %s", err, hint)
		}
		fmt.Fprintln(stderr, redactChatError(*cfg, err))
		return nil, exitAuth
	}
	if warning != "" {
		logger.Log(ctx, "cli.chat.token_validation_warning", slog.String("warning", warning))
		fmt.Fprintln(stderr, warning)
	}
	// The token owns the IRC identity; the config value is only a fallback for
	// when validation could not reach Twitch.
	if resolvedLogin != "" {
		cfg.Twitch.Username = resolvedLogin
	}
	if strings.TrimSpace(cfg.Twitch.Username) == "" {
		fmt.Fprintln(stderr, "could not determine the Twitch login for this token; run `twi doctor`, or set TWI_TWITCH_USERNAME to the account the token belongs to")
		return nil, exitAuth
	}
	if notice := refreshCapabilityWarning(cfg.Twitch); notice != "" {
		logger.Log(ctx, "cli.chat.refresh_unavailable")
		fmt.Fprintln(stderr, notice)
	}
	return channels, exitOK
}

// validateLiveChatConfig checks the credentials live chat cannot start
// without. A username is deliberately not one of them: the IRC login is
// derived from whoever the OAuth token belongs to (see validateLiveChatToken),
// so configuring it is optional and only ever used as a fallback when token
// validation is unreachable.
func validateLiveChatConfig(cfg config.Config) error {
	if !cfg.Twitch.OAuthToken.Present() {
		return errors.New("missing Twitch credentials: set TWI_TWITCH_OAUTH_TOKEN or TWITCH_ACCESS_TOKEN for live chat, or run `twi chat --mock`; OAuth token must include chat:read and chat:edit")
	}
	return nil
}

// validateLiveChatToken validates the configured OAuth token and returns the
// Twitch login that IRC should authenticate as.
//
// Twitch requires the IRC NICK to be the account the token was issued to, and
// the token is the only authoritative source of that. So the validated login
// wins over any configured twitch_username: honoring a stale config value
// here would guarantee Twitch rejects the connection. A configured value that
// disagrees is reported as a warning, not an error - it is a stale setting,
// not a reason to refuse to start.
//
// The channel being joined is entirely separate: any account can read and
// send in any channel it is not banned from.
func validateLiveChatToken(ctx context.Context, cfg config.Config, validator auth.TokenValidator) (login string, warning string, err error) {
	if validator == nil {
		return "", "warning: Twitch OAuth token validation is unavailable; continuing to IRC authentication. Run `twi doctor` to verify token identity, expiry, and scopes.", nil
	}

	validation, err := validator.ValidateToken(ctx, cfg.Twitch.TokenCredentials())
	redactor := parse.TwitchRedactor(cfg)
	if err != nil {
		detail := redactChatError(cfg, err)
		return "", "warning: Twitch OAuth token validation failed (" + detail + "); continuing to IRC authentication. Run `twi doctor` to verify token identity, expiry, and scopes.", nil
	}

	resolved := strings.TrimSpace(validation.Identity.Login)
	if stale := staleUsernameWarning(cfg.Twitch.Username, resolved); stale != "" {
		warning = stale
	}

	missing := validation.MissingRequiredIRCScopes()
	if len(missing) > 0 {
		return "", "", liveTokenValidationError(redactor, "missing required scopes: "+strings.Join(auth.ScopeValues(missing), ", "))
	}

	switch validation.Status {
	case auth.TokenValidationValid, auth.TokenValidationWrongUser:
		// WrongUser only means the configured username disagrees with the
		// token. The token is authoritative, so this is survivable.
		return resolved, warning, nil
	case auth.TokenValidationMalformed:
		return "", "", liveTokenValidationError(redactor, liveTokenValidationDetail(validation, "malformed OAuth token"))
	case auth.TokenValidationExpired:
		return "", "", liveTokenValidationError(redactor, liveTokenValidationDetail(validation, "OAuth token expired"))
	default:
		return "", "", liveTokenValidationError(redactor, liveTokenValidationDetail(validation, "token validation returned unknown state"))
	}
}

// staleUsernameWarning reports a configured twitch_username that disagrees
// with the token's owner. twi uses the token's login regardless; the warning
// exists so the stale setting is visible rather than silently overridden.
func staleUsernameWarning(configured, resolved string) string {
	if !auth.LoginMismatch(configured, resolved) {
		return ""
	}
	return fmt.Sprintf(
		"warning: configured twitch_username %q is not the OAuth token's account; connecting as %q instead. Update or remove twitch_username to silence this.",
		configured, resolved,
	)
}

func liveTokenValidationError(redactor secret.Redactor, detail string) error {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		detail = "token is not valid for live IRC chat"
	}
	detail = config.RedactDisplayValue(redactor.RedactDisplay(detail))
	return fmt.Errorf("twitch OAuth token validation failed: %s. Run `twi doctor`; live chat requires chat:read and chat:edit scopes, matching username, and an unexpired token. Use `twi chat --mock` for credential-free mode", detail)
}

func liveTokenValidationDetail(validation auth.TokenValidationResult, fallback string) string {
	if detail := strings.TrimSpace(validation.Detail); detail != "" {
		return detail
	}
	return fallback
}

// redactChatError strips terminal controls and redacts configured secrets,
// credential patterns, and strict markers from err for stderr display.
func redactChatError(cfg config.Config, err error) string {
	return redactChatErrorWith(parse.TwitchRedactor(cfg), err)
}

// redactChatErrorWith is redactChatError over redactor's secrets.
func redactChatErrorWith(redactor secret.Redactor, err error) string {
	if err == nil {
		return ""
	}
	return config.RedactDisplayValue(redactor.RedactDisplay(err.Error()))
}
