package cli

import (
	"context"
	"io"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	acct "github.com/worxbend/twi/internal/cli/account"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/theme"
)

// runner owns dependency overrides for one invocation. No mutable command factories are shared.
type runner struct {
	environ []string // KEY=value process environment; commands read no other
	dataDeps
	historyDeps
	credentialDeps
	chatDeps
	doctorDeps
	loginDeps
}

// newRunner wires deps into the seams over environ. Each default reads r
// when called, not when built, so a test may replace r.environ or another
// seam after newRunner returns.
func newRunner(deps Dependencies, environ []string) *runner {
	r := &runner{environ: environ}
	r.dataDeps = dataDeps{
		openDelivery: deps.OpenDelivery,
		openReader:   r.makeDataReader,
		newReader:    deps.NewReader,
	}
	r.historyDeps = historyDeps{
		openHistoryReader:         deps.OpenHistoryReader,
		openHistoryWriter:         deps.OpenHistoryWriter,
		openExistingHistoryWriter: deps.OpenExistingHistoryWriter,
		openHistorySessions:       deps.OpenHistorySessions,
		backupHistory:             deps.BackupHistory,
	}
	r.credentialDeps = credentialDeps{
		newCredentialStore: func() (credentials.Store, error) {
			return deps.OpenCredentialStore(paths.FromEnviron(r.environ), "")
		},
		newNamedCredentialStore: func(name string) (credentials.Store, error) {
			return deps.OpenCredentialStore(paths.FromEnviron(r.environ), name)
		},
		listAccounts: deps.ListAccounts,
		lockCredentials: func(ctx context.Context, store credentials.Store, action func() error) error {
			return lockCredentialStore(ctx, paths.FromEnviron(r.environ), store, action)
		},
	}
	r.chatDeps = newChatDeps(r, deps)
	r.doctorDeps = newDoctorDeps(r, deps.NewTokenValidator)
	r.loginDeps = loginDeps{
		newLoginFlow: func() auth.LoginFlow {
			return auth.NewTwitchOAuthLoginFlow(auth.TwitchOAuthLoginFlowConfig{})
		},
		newDeviceLoginFlow: func() auth.DeviceLoginFlow {
			return auth.NewTwitchDeviceLogin(auth.DeviceLoginConfig{})
		},
		newLoginContext: context.WithTimeout,
		newLoginCallbackWaiter: func(redirectURI string, expectedState secret.Secret) (credentials.CallbackWaiter, error) {
			waiter, err := acct.NewCallbackWaiter(redirectURI, expectedState)
			if err != nil {
				return nil, err
			}
			return waiter, nil
		},
		openLoginBrowser:       r.openBrowser,
		browserExitGracePeriod: 500 * time.Millisecond,
	}
	return r
}

// newChatDeps wires the chat seams. The default shell reads r's notifier and
// doctor validator when it runs.
func newChatDeps(r *runner, deps Dependencies) chatDeps {
	return chatDeps{
		notifier:    deps.Notifier,
		newChatAuth: deps.NewChatAuth,
		newChatSource: func(ctx context.Context, cfg config.Config, manager *runtimeauth.Manager, logger debuglog.Logger, recorder livechat.Recorder) (livechat.Source, error) {
			source, err := livechat.NewIRCSource(ctx, deps.NewChatTransport(cfg, manager, logger), parse.ChannelKeys(cfg.Chat.DefaultChannels), recorder, logger)
			if err != nil {
				return nil, err
			}
			return source, nil
		},
		newLiveClientOptions: deps.NewLiveClientOptions,
		runLiveChat: func(w io.Writer, cfg config.Config, source livechat.Source, opts app.ClientOptions) error {
			opts.Preferences = cfg.PreferencesFile()
			return shellExit(app.RunClientWithOptions(w, cfg.Shell(), source, r.withNotifier(opts)))
		},
		newLiveTokenValidator: func() auth.TokenValidator { return r.newDoctorTokenValidator() },
	}
}

// newDoctorDeps wires the doctor seams. The report reads r's environment,
// probe and validator when it runs.
func newDoctorDeps(r *runner, newTokenValidator func() auth.TokenValidator) doctorDeps {
	return doctorDeps{
		newDoctorTokenValidator: newTokenValidator,
		doctorReachabilityProbe: doctor.ProbeTLS,
		buildDoctorReport: func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report {
			return doctor.RunWithOptions(ctx, cfg, doctor.Options{
				Environ:           r.environ,
				ThemeNames:        theme.Names(),
				Build:             doctor.RuntimeBuild(buildIdentity()),
				ConfigLoadError:   cfgErr,
				ReachabilityProbe: r.doctorReachabilityProbe,
				TokenValidator:    r.newDoctorTokenValidator(),
			})
		},
	}
}

// Process is what the operating system hands the program; main reads it,
// and the cli package reads no process state of its own.
type Process struct {
	Args           []string // command line after the program name
	Environ        []string // KEY=value
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Program runs twi's commands over one set of dependencies.
type Program struct {
	deps Dependencies
}

// New returns the program that runs commands over deps.
func New(deps Dependencies) Program { return Program{deps: deps} }

// RunContext runs p's command line under ctx and returns its exit code.
func (prog Program) RunContext(ctx context.Context, p Process) int {
	return newRunner(prog.deps, p.Environ).RunContext(ctx, p.Args, p.Stdin, p.Stdout, p.Stderr)
}
