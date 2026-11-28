package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

// runLiveChatSessionContext connects the shell to real Twitch chat: it loads
// stored credentials, validates the token and resolves the login it belongs
// to, then wires the transports and runs the UI.
func (r *runner) runLiveChatSessionContext(ctx context.Context, cfg config.Config, stdout, stderr io.Writer, settings ...chatOptions) (result int) {
	status, err := r.applyStoredCredentials(ctx, &cfg)
	if err != nil {
		fmt.Fprintf(stderr, "load credentials: %s\n", config.RedactDisplayValue(err.Error()))
		return 1
	}
	logger, closeLog, ok := openDebugLoggerOrReport(cfg, stderr)
	if !ok {
		return 1
	}
	defer closeLog()
	logger.Log(ctx, "cli.chat.start",
		slog.Bool("mock", false),
		slog.Int("channel_count", len(cfg.DefaultChannels)),
	)
	if !r.resolveLiveChatIdentityContext(ctx, &cfg, status, logger, stderr) {
		return 2
	}

	// One holder is shared by the IRC transport and every Helix client, so a
	// refresh reaches all of them rather than only the connection that
	// performed it. The logger learns each rotated token through it.
	holder := &credentialHolder{creds: cfg.Twitch, debugLog: logger}
	var recorder *history.Attachment
	var opts chatOptions
	if len(settings) > 0 {
		opts = settings[0]
	}
	if opts.recordHistory != "" {
		var err error
		recorder, err = history.OpenAttachment(ctx, opts.recordHistory, channelKeys(cfg.DefaultChannels), "irc")
		if err != nil {
			fmt.Fprintf(stderr, "history recorder: %s\n", config.RedactDisplayValue(err.Error()))
			return 7
		}
		defer func() {
			if err := recorder.Close(); err != nil {
				fmt.Fprintf(stderr, "history recorder: %s\n", config.RedactDisplayValue(err.Error()))
				result = 7
			}
		}()
	}
	var capture app.ChatRecorder
	if recorder != nil {
		capture = recorder
	}
	client, err := r.newChatSource(ctx, cfg, holder, logger, status, capture)
	if err != nil {
		logger.Log(ctx, "cli.chat.failed", slog.String("error", err.Error()))
		fmt.Fprintf(stderr, "start Twitch IRC chat: %v\n", err)
		return 1
	}
	if opts.allowSend {
		sender, err := r.newAcknowledgedSender(ctx, cfg, status)
		if err != nil {
			_ = client.Close()
			fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
			return producerAuthErrorCode(err)
		}
		if ircSource, ok := client.(*app.ServiceIRCClient); ok {
			client = &ircSendingSource{ServiceIRCClient: ircSource, sender: sender}
		} else {
			_ = client.Close()
			fmt.Fprintln(stderr, "acknowledged sends require the shared IRC source")
			return 2
		}
	}
	options := withDebugLogger(r.newLiveClientOptionsWithHolder(cfg, holder), logger)
	options.Context = ctx
	options.Recorder = capture
	if err := r.runLiveChat(stdout, cfg, client, options); err != nil {
		logger.Log(ctx, "cli.chat.failed", slog.String("error", err.Error()))
		fmt.Fprintf(stderr, "live chat: %v\n", err)
		return 1
	}
	logger.Log(ctx, "cli.chat.complete", slog.Bool("mock", false))
	return 0
}

// resolveLiveChatIdentityContext validates the configured credentials and
// token and resolves the login IRC should authenticate as into cfg, printing
// any warnings along the way. ok is false when live chat cannot start and the
// caller should exit with status 2.
func (r *runner) resolveLiveChatIdentityContext(ctx context.Context, cfg *config.Config, status credentialLoadStatus, logger debuglog.Logger, stderr io.Writer) (ok bool) {
	if err := validateLiveChatConfig(*cfg); err != nil {
		fmt.Fprintln(stderr, err)
		return false
	}
	resolvedLogin, warning, err := validateLiveChatToken(ctx, *cfg, r.newLiveTokenValidator())
	if err != nil {
		logger.Log(ctx, "cli.chat.token_validation_failed", slog.String("error", err.Error()))
		if hint := credentialPrecedenceHint(status); hint != "" {
			err = fmt.Errorf("%w %s", err, hint)
		}
		fmt.Fprintln(stderr, err)
		return false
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
		return false
	}
	if notice := refreshCapabilityWarning(cfg.Twitch); notice != "" {
		logger.Log(ctx, "cli.chat.refresh_unavailable")
		fmt.Fprintln(stderr, notice)
	}
	return true
}

// validateLiveChatConfig checks the credentials live chat cannot start
// without. A username is deliberately not one of them: the IRC login is
// derived from whoever the OAuth token belongs to (see validateLiveChatToken),
// so configuring it is optional and only ever used as a fallback when token
// validation is unreachable.
func validateLiveChatConfig(cfg config.Config) error {
	if _, err := twitch.ParseChannels(cfg.DefaultChannels); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.Twitch.OAuthToken) == "" {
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

	credentials := twitch.TokenCredentials{
		Username:     cfg.Twitch.Username,
		OAuthToken:   cfg.Twitch.OAuthToken,
		RefreshToken: cfg.Twitch.RefreshToken,
		ClientID:     cfg.Twitch.ClientID,
		ClientSecret: cfg.Twitch.ClientSecret,
	}
	validation, err := validator.ValidateToken(ctx, credentials)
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
func newTwitchSecretRedactor(cfg config.Config) auth.Redactor {
	return auth.NewRedactor(
		auth.NewSecret(cfg.Twitch.OAuthToken),
		auth.NewSecret(cfg.Twitch.RefreshToken),
		auth.NewSecret(cfg.Twitch.ClientSecret),
	)
}

func liveTokenValidationError(redactor auth.Redactor, detail string) error {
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
