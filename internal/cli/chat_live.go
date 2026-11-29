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
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// runLiveChatSessionContext connects the shell to real Twitch chat: it loads
// stored credentials, validates the token and resolves the login it belongs
// to, then wires the transports and runs the UI.
func (r *runner) runLiveChatSessionContext(ctx context.Context, cfg config.Config, stdout, stderr io.Writer, settings ...chatOptions) (result exitCode) {
	status, err := r.applyStoredCredentials(ctx, &cfg)
	if err != nil {
		fmt.Fprintf(stderr, "load credentials: %s\n", config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	logger, closeLog, ok := openDebugLoggerOrReport(cfg, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	logger.Log(ctx, "cli.chat.start",
		slog.Bool("mock", false),
		slog.Int("channel_count", len(cfg.DefaultChannels)),
	)
	if code := r.resolveLiveChatIdentityContext(ctx, &cfg, status, logger, stderr); code != exitOK {
		return code
	}

	// One holder is shared by the IRC transport and every Helix client, so a
	// refresh reaches all of them rather than only the connection that
	// performed it. The logger learns each rotated token through it.
	holder := &credentialHolder{creds: cfg.Twitch.TokenCredentials().Credential(), debugLog: logger}
	var recorder *history.Attachment
	var opts chatOptions
	if len(settings) > 0 {
		opts = settings[0]
	}
	if opts.recordHistory != "" {
		var err error
		recorder, err = history.OpenAttachment(ctx, opts.recordHistory, channelKeys(cfg.DefaultChannels), automation.TransportIRC)
		if err != nil {
			fmt.Fprintf(stderr, "history recorder: %s\n", config.RedactDisplayValue(err.Error()))
			return exitLocalIO
		}
		defer func() {
			if err := recorder.Close(); err != nil {
				fmt.Fprintf(stderr, "history recorder: %s\n", config.RedactDisplayValue(err.Error()))
				result = exitLocalIO
			}
		}()
	}
	var capture livechat.Recorder
	if recorder != nil {
		capture = recorder
	}
	client, err := r.newChatSource(ctx, cfg, holder, logger, status, capture)
	if err != nil {
		logger.Log(ctx, "cli.chat.failed", slog.String("error", err.Error()))
		fmt.Fprintf(stderr, "start Twitch IRC chat: %s\n", config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	if opts.allowSend {
		sender, err := r.newAcknowledgedSender(ctx, cfg, status)
		if err != nil {
			_ = client.Close()
			fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
			return classifyProducerError(err)
		}
		if ircSource, ok := client.(*livechat.IRCSource); ok {
			client = &ircSendingSource{IRCSource: ircSource, sender: sender}
		} else {
			_ = client.Close()
			fmt.Fprintln(stderr, "acknowledged sends require the shared IRC source")
			return exitUsage
		}
	}
	options := r.newLiveClientOptionsWithHolder(cfg, holder)
	options.DebugLogger, options.Context, options.Recorder = logger, ctx, capture
	if err := r.runLiveChat(stdout, cfg, client, options); err != nil {
		logger.Log(ctx, "cli.chat.failed", slog.String("error", err.Error()))
		fmt.Fprintf(stderr, "live chat: %s\n", config.RedactDisplayValue(err.Error()))
		return exitInternal
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", false))
	return exitOK
}

// resolveLiveChatIdentityContext validates the configured credentials and
// token and resolves the login IRC should authenticate as into cfg, printing
// any warnings along the way. It returns exitOK when live chat can start;
// otherwise the caller exits with the code: exitUsage for an invalid channel,
// exitAuth for missing or rejected credentials.
func (r *runner) resolveLiveChatIdentityContext(ctx context.Context, cfg *config.Config, status credentialLoadStatus, logger debuglog.Logger, stderr io.Writer) exitCode {
	if _, err := twitch.ParseChannels(cfg.DefaultChannels); err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	if err := validateLiveChatConfig(*cfg); err != nil {
		fmt.Fprintln(stderr, err)
		return exitAuth
	}
	resolvedLogin, warning, err := validateLiveChatToken(ctx, *cfg, r.newLiveTokenValidator())
	if err != nil {
		logger.Log(ctx, "cli.chat.token_validation_failed", slog.String("error", err.Error()))
		if hint := credentialPrecedenceHint(status); hint != "" {
			err = fmt.Errorf("%w %s", err, hint)
		}
		fmt.Fprintln(stderr, err)
		return exitAuth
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
		return exitAuth
	}
	if notice := refreshCapabilityWarning(cfg.Twitch); notice != "" {
		logger.Log(ctx, "cli.chat.refresh_unavailable")
		fmt.Fprintln(stderr, notice)
	}
	return exitOK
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
func validateLiveChatToken(ctx context.Context, cfg config.Config, validator twitch.TokenValidator) (login string, warning string, err error) {
	if validator == nil {
		return "", "warning: Twitch OAuth token validation is unavailable; continuing to IRC authentication. Run `twi doctor` to verify token identity, expiry, and scopes.", nil
	}

	validation, err := validator.ValidateToken(ctx, cfg.Twitch.TokenCredentials())
	redactor := newTwitchSecretRedactor(cfg)
	if err != nil {
		detail := config.RedactDisplayValue(redactor.Redact(err.Error()))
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
	case twitch.TokenValidationValid, twitch.TokenValidationWrongUser:
		// WrongUser only means the configured username disagrees with the
		// token. The token is authoritative, so this is survivable.
		return resolved, warning, nil
	case twitch.TokenValidationMalformed:
		return "", "", liveTokenValidationError(redactor, liveTokenValidationDetail(validation, "malformed OAuth token"))
	case twitch.TokenValidationExpired:
		return "", "", liveTokenValidationError(redactor, liveTokenValidationDetail(validation, "OAuth token expired"))
	default:
		return "", "", liveTokenValidationError(redactor, liveTokenValidationDetail(validation, "token validation returned unknown state"))
	}
}

// staleUsernameWarning reports a configured twitch_username that disagrees
// with the token's owner. twi uses the token's login regardless; the warning
// exists so the stale setting is visible rather than silently overridden.
func staleUsernameWarning(configured, resolved string) string {
	if !twitch.LoginMismatch(configured, resolved) {
		return ""
	}
	return fmt.Sprintf(
		"warning: configured twitch_username %q is not the OAuth token's account; connecting as %q instead. Update or remove twitch_username to silence this.",
		configured, resolved,
	)
}

// newTwitchSecretRedactor redacts the Twitch secrets a loaded config can
// already carry. Login flows extend the result with With as the OAuth
// handshake teaches them new secrets.
func newTwitchSecretRedactor(cfg config.Config) secret.Redactor {
	return secret.NewRedactor(cfg.Twitch.OAuthToken, cfg.Twitch.RefreshToken, cfg.Twitch.ClientSecret)
}

func liveTokenValidationError(redactor secret.Redactor, detail string) error {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		detail = "token is not valid for live IRC chat"
	}
	detail = config.RedactDisplayValue(redactor.Redact(detail))
	return fmt.Errorf("twitch OAuth token validation failed: %s. Run `twi doctor`; live chat requires chat:read and chat:edit scopes, matching username, and an unexpired token. Use `twi chat --mock` for credential-free mode", detail)
}

func liveTokenValidationDetail(validation twitch.TokenValidationResult, fallback string) string {
	if detail := strings.TrimSpace(validation.Detail); detail != "" {
		return detail
	}
	return fallback
}
