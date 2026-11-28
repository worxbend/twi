package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

const (
	defaultLoginRedirectURI = "http://localhost:1337/api/connect/twitch/callback"
	defaultLoginTimeout     = 5 * time.Minute
)

func (r *runner) runLoginContext(ctx context.Context, args []string, stdout, stderr io.Writer) exitCode {
	opts, code, ok := parseLoginFlags(args, stdout, stderr)
	if !ok {
		return code
	}
	if err := r.selectAccount(opts.account); err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	overrides := config.Overrides{ConfigPath: opts.configPath}
	applyDebugFlagOverrides(&overrides, opts.debugFlags)
	cfg, ok := loadSessionConfigOrReport(overrides, stderr)
	if !ok {
		return exitInternal
	}
	// An explicit --redirect-uri wins; otherwise the config file's value is
	// preferred over the built-in default, so a Twitch app registered with a
	// different callback URL works without repeating the flag every time.
	redirectURI := opts.redirectURI
	if !opts.redirectURIExplicit {
		if configured := strings.TrimSpace(cfg.Twitch.RedirectURL); configured != "" {
			redirectURI = configured
		}
	}
	if opts.writeDefaultConfig && !opts.dryRun {
		wrote, err := writeDefaultConfigIfMissing(cfg)
		if err != nil {
			fmt.Fprintf(stderr, "write default config: %s\n", config.RedactDisplayValue(err.Error()))
			return exitInternal
		}
		if wrote {
			fmt.Fprintf(stdout, "Default config written to %s.\n", config.RedactDisplayValue(cfg.Path))
		} else {
			fmt.Fprintf(stdout, "Config already exists at %s; left unchanged.\n", config.RedactDisplayValue(cfg.Path))
		}
	}
	logger, closeLog, ok := openDebugLoggerOrReport(cfg, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	logger.Log(context.Background(), "cli.login.start",
		slog.Bool("dry_run", opts.dryRun),
		slog.String("redirect_uri", redirectURI),
		slog.Int64("timeout_ms", int64(opts.timeout/time.Millisecond)),
	)

	if opts.dryRun {
		if opts.device {
			fmt.Fprintf(stdout, "Device login for scopes: %s\nNo browser, callback listener, or network request during dry-run.\n", strings.Join(auth.ScopeValues(loginCapabilityScopes(opts.capability)), ", "))
			return exitOK
		}
		printLoginDryRun(stdout, cfg, redirectURI, opts.timeout, opts.capability)
		logger.Log(context.Background(), "cli.login.complete", slog.Bool("dry_run", true))
		return exitOK
	}

	if opts.device {
		return r.deviceLoginAndSave(ctx, deviceLogin{cfg: cfg, opts: opts, logger: logger}, stdout, stderr)
	}
	return r.loginAndSaveCredentialsContext(ctx, cfg, opts, redirectURI, logger, stdout, stderr)
}

// loginAndSaveCredentials performs the interactive half of `twi login`: it
// opens the browser for authorization, waits for the localhost callback,
// exchanges the code for tokens, and saves them. It returns the process exit
// code, having already reported any failure to stderr and the debug log.
//
// It is separate from runLogin so the command's setup -- flags, config, the
// debug log, --dry-run -- can be read without the OAuth handshake in the way,
// and so the handshake itself reads as one sequence of steps.
func (r *runner) loginAndSaveCredentialsContext(parent context.Context, cfg config.Config, opts loginOptions, redirectURI string, logger debuglog.Logger, stdout, stderr io.Writer) exitCode {
	request := auth.LoginRequest{
		ClientID:     strings.TrimSpace(cfg.Twitch.ClientID),
		ClientSecret: secret.NewSecret(cfg.Twitch.ClientSecret),
		RedirectURI:  strings.TrimSpace(redirectURI),
		Scopes:       loginCapabilityScopes(opts.capability),
	}
	// The redactor starts with the secrets already in the config and is
	// extended as the login learns more of them, so every message printed or
	// logged from here on redacts everything known at that point.
	redactor := newTwitchSecretRedactor(cfg)
	// reportFailure performs the pair every failure path below does -- log the
	// failed step to the debug log, then print the redacted error. It closes
	// over logger and redactor so each failure reports with the secrets known
	// at that point.
	reportFailure := func(event, action string, err error) {
		logger.Log(context.Background(), event, slog.String("error", redactor.Redact(err.Error())))
		printLoginError(stderr, action, err, redactor)
	}
	if err := validateLoginConfig(request); err != nil {
		reportFailure("cli.login.config_invalid", "validate login config", err)
		return exitUsage
	}

	store, err := r.credentialStore()
	if err == nil && store == nil {
		err = errors.New(credentialStoreUnavailableMsg)
	}
	if err != nil {
		reportFailure("cli.login.storage_failed", "prepare credential storage", err)
		return exitLocalIO
	}

	ctx, cancel := r.newLoginContext(opts.timeout)
	stopParent := context.AfterFunc(parent, cancel)
	defer stopParent()
	defer cancel()

	flow := r.newLoginFlow()
	challenge, err := flow.BeginLogin(ctx, request)
	if err != nil {
		reportFailure("cli.login.begin_failed", "start login", err)
		return exitInternal
	}
	waiter, err := r.newLoginCallbackWaiter(request.RedirectURI, challenge.State)
	if err != nil {
		reportFailure("cli.login.callback_unavailable", "prepare login callback", err)
		return exitUsage
	}
	defer waiter.Close()
	logger = logger.WithSecrets(challenge.AuthorizationURL, challenge.State)
	logger.Log(context.Background(), "cli.login.begin_succeeded",
		slog.Int("scope_count", len(challenge.Scopes)),
		slog.Time("expires_at", challenge.ExpiresAt),
	)

	redactor = redactor.With(challenge.AuthorizationURL, challenge.State)

	fmt.Fprintf(stdout, "Starting Twitch OAuth login for scopes: %s\n", strings.Join(auth.ScopeValues(challenge.Scopes), ", "))
	fmt.Fprintln(stdout, "A browser window will open. Approve the requested scopes, then return to this terminal.")
	fmt.Fprintln(stdout, "Tokens will be validated, saved privately, and never printed.")

	if err := r.openLoginBrowser(ctx, challenge.AuthorizationURL.Reveal()); err != nil {
		reportFailure("cli.login.browser_failed", "open browser", err)
		return exitInternal
	}
	logger.Log(context.Background(), "cli.login.browser_opened")

	callback, err := waiter.Wait(ctx)
	if err != nil {
		reportFailure("cli.login.callback_failed", "wait for OAuth callback", err)
		return exitInternal
	}
	logger = logger.WithSecrets(callback.Code, callback.State, callback.ExpectedState)
	logger.Log(context.Background(), "cli.login.callback_received",
		slog.Bool("has_code", callback.Code.Present()),
		slog.Bool("state_present", callback.State.Present()),
	)

	redactor = redactor.With(callback.Code, callback.State, callback.ExpectedState)
	result, err := flow.CompleteLogin(ctx, callback)
	if err != nil {
		reportFailure("cli.login.complete_failed", "complete login", err)
		return exitInternal
	}
	logger = logger.WithSecrets(result.Tokens.AccessToken, result.Tokens.RefreshToken)
	logger.Log(context.Background(), "cli.login.complete_succeeded",
		slog.String("login", result.Identity.Login),
		slog.Int("scope_count", len(result.Scopes)),
		slog.Bool("refresh_available", result.Tokens.RefreshAvailable()),
	)

	redactor = redactor.With(result.Tokens.AccessToken, result.Tokens.RefreshToken)
	record := storage.CredentialRecordFromLoginResult(result, request.ClientID, time.Now().UTC())
	if err := store.SaveCredentials(ctx, record); err != nil {
		reportFailure("cli.login.save_failed", "save credentials", err)
		return exitLocalIO
	}
	logger.Log(context.Background(), "cli.login.save_succeeded")
	printLoginSuccess(stdout, result, redactor, r.account)
	logger.Log(context.Background(), "cli.login.complete", slog.Bool("dry_run", false))
	return exitOK
}

// writeDefaultConfigIfMissing writes the effective non-secret config (built-in
// defaults merged with any already-present env vars) to cfg.Path, but only
// when no file exists there yet, so a user can inspect and edit a starter
// config.toml before authenticating. It never overwrites an existing file.
func writeDefaultConfigIfMissing(cfg config.Config) (wrote bool, err error) {
	if strings.TrimSpace(cfg.Path) == "" {
		return false, errors.New("config path is empty")
	}
	switch _, statErr := os.Stat(cfg.Path); {
	case statErr == nil:
		return false, nil
	case !errors.Is(statErr, os.ErrNotExist):
		return false, statErr
	}
	if err := config.WriteNonSecretFile(cfg.Path, cfg); err != nil {
		return false, err
	}
	return true, nil
}

func validateLoginConfig(request auth.LoginRequest) error {
	var missing []string
	if strings.TrimSpace(request.ClientID) == "" {
		missing = append(missing, "TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID")
	}
	if !request.ClientSecret.Present() {
		missing = append(missing, "TWI_TWITCH_CLIENT_SECRET or TWITCH_CLIENT_SECRET")
	}
	if strings.TrimSpace(request.RedirectURI) == "" {
		missing = append(missing, "--redirect-uri")
	}
	if len(missing) > 0 {
		return fmt.Errorf("login requires %s; existing env/config token credentials still work for `twi chat`, and saved credentials are used on supported Unix platforms when those sources are empty", strings.Join(missing, " and "))
	}
	return nil
}

// loginCapabilityScopes returns the scopes a --capability value requests.
// It ignores the ok result because parseLoginFlags already rejected an
// unknown capability with exit 2; an empty capability means "tui".
func loginCapabilityScopes(capability string) []auth.Scope {
	scopes, _ := auth.CapabilityScopes(capability)
	return scopes
}
