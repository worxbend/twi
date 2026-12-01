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
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
)

const (
	defaultLoginRedirectURI = "http://localhost:1337/api/connect/twitch/callback"
	defaultLoginTimeout     = 5 * time.Minute
)

func (r *runner) runLoginContext(ctx context.Context, in invocation) exitCode {
	stdout, stderr := in.stdout, in.stderr
	opts, err := parseLoginFlags(in.args, stdout, stderr)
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

// loginAndSaveCredentials performs the interactive half of `twi login`
// through credentials.LoginService: it opens the browser for authorization,
// waits for the localhost callback, exchanges the code for tokens, and saves
// them. It returns the process exit code, having already reported any
// failure to stderr and the debug log.
//
// It is separate from runLogin so the command's setup -- flags, config, the
// debug log, --dry-run -- can be read without the OAuth handshake in the way.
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

	session, ok := r.loginSession(parent, opts, report, r.newLoginContext)
	if !ok {
		return exitLocalIO
	}
	login := credentials.LoginService{LoginSession: session, Flow: r.newLoginFlow(), Callback: r.loginCallback, OpenBrowser: r.openLoginBrowser}
	result, err := login.Run(parent, request)
	return report.finish(parent, result, err)
}

// loginCallback starts the localhost callback listener of one browser login.
func (d loginDeps) loginCallback(redirectURI string, state secret.Secret) (credentials.CallbackWaiter, error) {
	return d.newLoginCallbackWaiter(redirectURI, state)
}

// loginSession opens the store a login of opts.account saves to. Both flows
// call it before any network step, so a broken store stops the login before
// the user authorizes anything. withTimeout bounds the login by
// opts.timeout. On failure it reports and returns false.
func (d credentialDeps) loginSession(ctx context.Context, opts loginOptions, report *loginReporter, withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)) (credentials.LoginSession, bool) {
	store, err := d.prepareLoginStore(opts.account)
	if err != nil {
		report.failure(ctx, "storage_failed", "prepare credential storage", err)
		return credentials.LoginSession{}, false
	}
	lock := func(ctx context.Context, action func() error) error { return d.lockCredentials(ctx, store, action) }
	return credentials.LoginSession{Store: store, Timeout: opts.timeout, WithTimeout: withTimeout, Events: report, Lock: lock}, true
}

// prepareLoginStore opens the credential store a login of account saves to.
func (d credentialDeps) prepareLoginStore(account string) (credentials.Store, error) {
	store, err := d.credentialStore(account)
	if err == nil && store == nil {
		err = errors.New(credentialStoreUnavailableMsg)
	}
	return store, err
}

// flow names the login flow in the "flow" attribute of every cli.login.*
// debug event, so both flows share event names.
func (o loginOptions) flow() string {
	if o.device {
		return "device"
	}
	return "browser"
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
