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
	opts, err := parseLoginFlags(args, stdout, stderr)
	if err != nil {
		return parseExit(err)
	}
	if err := validateAccount(opts.account); err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	overrides := config.Overrides{ConfigPath: opts.configPath}
	applyDebugFlagOverrides(&overrides, opts.debugFlags)
	cfg, ok := loadSessionConfigOrReport(r.environ, overrides, stderr)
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
	logger, closeLog, ok := openDebugLoggerOrReport(cfg, r.environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	report := &loginReporter{stdout: stdout, stderr: stderr, logger: logger, redactor: newTwitchSecretRedactor(cfg), flow: opts.flow(), account: opts.account}
	report.event(ctx, "start",
		slog.Bool("dry_run", opts.dryRun),
		slog.String("redirect_uri", redirectURI),
		slog.Int64("timeout_ms", int64(opts.timeout/time.Millisecond)),
	)

	if opts.dryRun {
		printFlowDryRun(stdout, cfg, opts, redirectURI)
		report.event(ctx, "complete", slog.Bool("dry_run", true))
		return exitOK
	}

	if opts.device {
		return r.deviceLoginAndSave(ctx, cfg, opts, report)
	}
	return r.loginAndSaveCredentialsContext(ctx, cfg, opts, redirectURI, report)
}

// printFlowDryRun prints what the selected login flow would do. Neither flow
// opens a browser, a callback listener or a network connection in a dry run.
func printFlowDryRun(stdout io.Writer, cfg config.Config, opts loginOptions, redirectURI string) {
	if opts.device {
		fmt.Fprintf(stdout, "Device login for scopes: %s\nNo browser, callback listener, or network request during dry-run.\n", strings.Join(auth.ScopeValues(loginCapabilityScopes(opts.capability)), ", "))
		return
	}
	printLoginDryRun(stdout, cfg, redirectURI, opts.timeout, opts.capability)
}

// loginAndSaveCredentials performs the interactive half of `twi login`: it
// opens the browser for authorization, waits for the localhost callback,
// exchanges the code for tokens, and saves them. It returns the process exit
// code, having already reported any failure to stderr and the debug log.
//
// It is separate from runLogin so the command's setup -- flags, config, the
// debug log, --dry-run -- can be read without the OAuth handshake in the way,
// and so the handshake itself reads as one sequence of steps.
func (r *runner) loginAndSaveCredentialsContext(parent context.Context, cfg config.Config, opts loginOptions, redirectURI string, report *loginReporter) exitCode {
	request := auth.LoginRequest{
		ClientID:     strings.TrimSpace(cfg.Twitch.ClientID),
		ClientSecret: cfg.Twitch.ClientSecret,
		RedirectURI:  strings.TrimSpace(redirectURI),
		Scopes:       loginCapabilityScopes(opts.capability),
	}
	if err := validateLoginConfig(request); err != nil {
		report.failure(parent, "config_invalid", "validate login config", err)
		return exitUsage
	}

	store, err := r.prepareLoginStore(opts.account)
	if err != nil {
		report.failure(parent, "storage_failed", "prepare credential storage", err)
		return exitLocalIO
	}

	ctx, cancel := r.newLoginContext(parent, opts.timeout)
	defer cancel()

	login := browserLogin{loginDeps: r.loginDeps, flow: r.newLoginFlow(), request: request, report: report}
	challenge, waiter, code := login.begin(ctx)
	if code != exitOK {
		return code
	}
	defer waiter.Close()
	callback, code := login.awaitCallback(ctx, challenge, waiter)
	if code != exitOK {
		return code
	}
	result, code := login.complete(ctx, callback)
	if code != exitOK {
		return code
	}
	return saveLoginResult(ctx, store, result, request.ClientID, report)
}

// browserLogin is the OAuth handshake of one browser login. Each step
// reports its own failure and returns the exit code; exitOK means go on.
type browserLogin struct {
	loginDeps
	flow    auth.LoginFlow
	request auth.LoginRequest
	report  *loginReporter
}

// begin starts the login and the localhost callback listener. The caller
// closes the returned waiter.
func (l browserLogin) begin(ctx context.Context) (auth.LoginChallenge, loginCallbackWaiter, exitCode) {
	challenge, err := l.flow.BeginLogin(ctx, l.request)
	if err != nil {
		l.report.failure(ctx, "begin_failed", "start login", err)
		return challenge, nil, exitInternal
	}
	waiter, err := l.newLoginCallbackWaiter(l.request.RedirectURI, challenge.State)
	if err != nil {
		l.report.failure(ctx, "callback_unavailable", "prepare login callback", err)
		return challenge, nil, exitUsage
	}
	l.report.learn(challenge.AuthorizationURL, challenge.State)
	l.report.event(ctx, "begin_succeeded",
		slog.Int("scope_count", len(challenge.Scopes)),
		slog.Time("expires_at", challenge.ExpiresAt),
	)
	return challenge, waiter, exitOK
}

// awaitCallback opens the browser on the authorization URL and waits for
// Twitch to redirect back to the callback listener.
func (l browserLogin) awaitCallback(ctx context.Context, challenge auth.LoginChallenge, waiter loginCallbackWaiter) (auth.LoginCallback, exitCode) {
	fmt.Fprintf(l.report.stdout, "Starting Twitch OAuth login for scopes: %s\n", strings.Join(auth.ScopeValues(challenge.Scopes), ", "))
	fmt.Fprintln(l.report.stdout, "A browser window will open. Approve the requested scopes, then return to this terminal.")
	fmt.Fprintln(l.report.stdout, "Tokens will be validated, saved privately, and never printed.")

	if err := l.openLoginBrowser(ctx, challenge.AuthorizationURL.Reveal()); err != nil {
		l.report.failure(ctx, "browser_failed", "open browser", err)
		return auth.LoginCallback{}, exitInternal
	}
	l.report.event(ctx, "browser_opened")

	callback, err := waiter.Wait(ctx)
	if err != nil {
		l.report.failure(ctx, "callback_failed", "wait for OAuth callback", err)
		return callback, exitInternal
	}
	l.report.learn(callback.Code, callback.State, callback.ExpectedState)
	l.report.event(ctx, "callback_received",
		slog.Bool("has_code", callback.Code.Present()),
		slog.Bool("state_present", callback.State.Present()),
	)
	return callback, exitOK
}

// complete exchanges the callback's code for tokens.
func (l browserLogin) complete(ctx context.Context, callback auth.LoginCallback) (auth.LoginResult, exitCode) {
	result, err := l.flow.CompleteLogin(ctx, callback)
	if err != nil {
		l.report.failure(ctx, "complete_failed", "complete login", err)
		return result, exitInternal
	}
	return result, exitOK
}

// prepareLoginStore opens the credential store a login of account saves to.
// Both flows call it before any network step, so a broken store stops the
// login before the user authorizes anything.
func (d credentialDeps) prepareLoginStore(account string) (storage.CredentialStore, error) {
	store, err := d.credentialStore(account)
	if err == nil && store == nil {
		err = errors.New(credentialStoreUnavailableMsg)
	}
	return store, err
}

// saveLoginResult is the shared last step of both flows: it registers the new
// tokens for redaction, logs the completed exchange, saves the credentials and
// prints the success summary.
func saveLoginResult(ctx context.Context, store storage.CredentialStore, result auth.LoginResult, clientID string, report *loginReporter) exitCode {
	report.learn(result.Tokens.AccessToken, result.Tokens.RefreshToken)
	report.event(ctx, "complete_succeeded",
		slog.String("login", result.Identity.Login),
		slog.Int("scope_count", len(result.Scopes)),
		slog.Bool("refresh_available", result.Tokens.RefreshAvailable()),
	)
	record := storage.CredentialRecordFromLoginResult(result, clientID, time.Now().UTC())
	if err := store.SaveCredentials(ctx, record); err != nil {
		report.failure(ctx, "save_failed", "save credentials", err)
		return exitLocalIO
	}
	report.event(ctx, "save_succeeded")
	printLoginSuccess(report.stdout, result, report.redactor, report.account)
	report.event(ctx, "complete", slog.Bool("dry_run", false))
	return exitOK
}

// flow names the login flow in the "flow" attribute of every cli.login.*
// debug event, so both flows share event names.
func (o loginOptions) flow() string {
	if o.device {
		return "device"
	}
	return "browser"
}

// loginReporter writes one login's debug events and user-facing messages.
// account is the selected --account, named in the success summary.
//
// The redactor starts with the secrets already in the config and is
// extended as the login learns more of them, so every message printed or
// logged from here on redacts everything known at that point.
type loginReporter struct {
	stdout, stderr io.Writer
	logger         debuglog.Logger
	redactor       secret.Redactor
	flow           string
	account        string
}

// learn registers secrets the login has just obtained with both the debug
// logger and the redactor.
func (l *loginReporter) learn(secrets ...secret.Secret) {
	l.logger.AddSecrets(secrets...)
	l.redactor = l.redactor.With(secrets...)
}

// event logs the login step as cli.login.<step>, tagged with the flow.
func (l *loginReporter) event(ctx context.Context, step string, attrs ...slog.Attr) {
	l.logger.Log(ctx, "cli.login."+step, append([]slog.Attr{slog.String("flow", l.flow)}, attrs...)...)
}

// failure performs the pair every failure path does -- log the failed step
// to the debug log, then print the redacted error -- with the secrets known
// at that point.
func (l *loginReporter) failure(ctx context.Context, step, action string, err error) {
	l.event(ctx, step, slog.String("error", l.redactor.Redact(err.Error())))
	printLoginError(l.stderr, action, err, l.redactor)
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
