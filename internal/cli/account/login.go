package account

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
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
)

const (
	DefaultRedirectURI  = "http://localhost:1337/api/connect/twitch/callback"
	defaultLoginTimeout = 5 * time.Minute
)

func (h Hooks) Login(ctx context.Context, in Invocation) exitCode {
	stdout, stderr := in.Stdout, in.Stderr
	opts, err := ParseLoginFlags(in.Args, stdout, stderr)
	if err != nil {
		return parse.Exit(err)
	}
	if err := parse.ValidateAccount(opts.Account); err != nil {
		fmt.Fprintln(stderr, parse.RedactErrorText(err.Error()))
		return exitUsage
	}
	overrides := config.Overrides{ConfigPath: opts.configPath}
	parse.ApplyDebug(&overrides, opts.debugFlags)
	cfg, ok := parse.LoadSession(h.Environ, overrides, stderr)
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
			fmt.Fprintf(stderr, "write default config: %s\n", config.RedactDisplayValue(parse.TwitchRedactor(cfg).RedactDisplay(err.Error())))
			return exitInternal
		}
		if wrote {
			fmt.Fprintf(stdout, "Default config written to %s.\n", config.RedactDisplayValue(cfg.Path))
		} else {
			fmt.Fprintf(stdout, "Config already exists at %s; left unchanged.\n", config.RedactDisplayValue(cfg.Path))
		}
	}
	logger, closeLog, ok := parse.OpenDebug(cfg, h.Environ, stderr)
	if !ok {
		return exitInternal
	}
	defer closeLog()
	report := &Reporter{Stdout: stdout, Stderr: stderr, logger: logger, redactor: parse.TwitchRedactor(cfg), Flow: opts.flow(), Account: opts.Account}
	report.event(ctx, "start", append([]slog.Attr{
		slog.Bool("dry_run", opts.dryRun),
		slog.Int64("timeout_ms", int64(opts.Timeout/time.Millisecond)),
	}, debuglog.URLFields("redirect_uri", redirectURI)...)...)

	if opts.dryRun {
		printFlowDryRun(stdout, cfg, opts, redirectURI)
		report.event(ctx, "complete", slog.Bool("dry_run", true))
		return exitOK
	}

	if opts.device {
		return h.DeviceLogin(ctx, cfg, opts, report)
	}
	return h.loginAndSave(ctx, cfg, opts, redirectURI, report)
}

// printFlowDryRun prints what the selected login flow would do. Neither flow
// opens a browser, a callback listener or a network connection in a dry run.
func printFlowDryRun(stdout io.Writer, cfg config.Config, opts Options, redirectURI string) {
	if opts.device {
		fmt.Fprintf(stdout, "Device login for scopes: %s\nNo browser, callback listener, or network request during dry-run.\n", strings.Join(auth.ScopeValues(loginCapabilityScopes(opts.Capability)), ", "))
		return
	}
	printLoginDryRun(stdout, cfg, redirectURI, opts.Timeout, opts.Capability)
}

// loginAndSaveCredentials performs the interactive half of `twi login`
// through credentials.LoginService: it opens the browser for authorization,
// waits for the localhost callback, exchanges the code for tokens, and saves
// them. It returns the process exit code, having already reported any
// failure to stderr and the debug log.
//
// It is separate from runLogin so the command's setup -- flags, config, the
// debug log, --dry-run -- can be read without the OAuth handshake in the way.
func (h Hooks) loginAndSave(parent context.Context, cfg config.Config, opts Options, redirectURI string, report *Reporter) exitCode {
	request := auth.LoginRequest{
		ClientID:     strings.TrimSpace(cfg.Twitch.ClientID),
		ClientSecret: cfg.Twitch.ClientSecret,
		RedirectURI:  strings.TrimSpace(redirectURI),
		Scopes:       loginCapabilityScopes(opts.Capability),
	}
	if err := validateLoginConfig(request); err != nil {
		report.failure(parent, "config_invalid", "validate login config", err)
		return exitUsage
	}

	session, ok := h.LoginSession(parent, opts, report)
	if !ok {
		return exitLocalIO
	}
	login := credentials.LoginService{LoginSession: session, Flow: h.NewLoginFlow(), Callback: h.NewCallbackWaiter, OpenBrowser: h.OpenBrowser}
	result, err := login.Run(parent, request)
	return report.finish(parent, result, err)
}

// LoginSession opens the store a login of opts.Account saves to. Both flows
// call it before any network step, so a broken store stops the login before
// the user authorizes anything. NewLoginContext bounds the login by
// opts.Timeout. On failure it reports and returns false.
func (h Hooks) LoginSession(ctx context.Context, opts Options, report *Reporter) (credentials.LoginSession, bool) {
	store, err := h.prepareLoginStore(opts.Account)
	if err != nil {
		report.failure(ctx, "storage_failed", "prepare credential storage", err)
		return credentials.LoginSession{}, false
	}
	lock := func(ctx context.Context, action func() error) error { return h.Lock(ctx, store, action) }
	return credentials.LoginSession{Store: store, Timeout: opts.Timeout, WithTimeout: h.NewLoginContext, Events: report, Lock: lock}, true
}

// prepareLoginStore opens the credential store a login of account saves to.
func (h Hooks) prepareLoginStore(account string) (credentials.Store, error) {
	store, err := h.Store(account)
	if err == nil && store == nil {
		err = errors.New(storeUnavailable)
	}
	return store, err
}

// flow names the login flow in the "flow" attribute of every cli.login.*
// debug event, so both flows share event names.
func (o Options) flow() string {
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
