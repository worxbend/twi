package cli

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// runner owns dependency overrides for one invocation. No mutable command factories are shared.
type runner struct {
	environ []string // KEY=value process environment; commands read no other
	dataDeps
	credentialDeps
	chatDeps
	doctorDeps
	loginDeps
}

// newRunner wires the production seams over environ. Each default reads r
// when called, not when built, so a test may replace r.environ or another
// seam after newRunner returns.
func newRunner(environ []string) *runner {
	r := &runner{environ: environ}
	r.dataDeps = dataDeps{
		openDelivery: newProducerDelivery,
		openReader:   r.makeDataReader,
	}
	r.credentialDeps = credentialDeps{
		newCredentialStore: func() (storage.CredentialStore, error) {
			return storage.NewDefaultCredentialStore(paths.FromEnviron(r.environ))
		},
		newNamedCredentialStore: func(name string) (storage.CredentialStore, error) {
			return storage.NewNamedCredentialStore(paths.FromEnviron(r.environ), name)
		},
		lockCredentials: func(ctx context.Context, store storage.CredentialStore, action func() error) error {
			return lockCredentialStore(ctx, paths.FromEnviron(r.environ), store, action)
		},
	}
	r.chatDeps = chatDeps{
		newChatSource: func(ctx context.Context, cfg config.Config, holder *credentials.Holder, logger debuglog.Logger, credentialStatus credentials.Resolution, recorder livechat.Recorder) (livechat.Source, error) {
			return livechat.NewIRCSource(ctx, liveIRCTransportFactory(cfg, holder, logger, credentialStatus), channelKeys(cfg.Chat.DefaultChannels), recorder, logger)
		},
		newLiveClientOptionsWithHolder: newLiveClientOptions,
		runLiveChat:                    runClientWithDesktopNotifier,
		newLiveTokenValidator:          func() auth.TokenValidator { return r.newDoctorTokenValidator() },
	}
	r.doctorDeps = newDoctorDeps(r)
	r.loginDeps = loginDeps{
		newLoginFlow: func() auth.LoginFlow {
			return auth.NewTwitchOAuthLoginFlow(auth.TwitchOAuthLoginFlowConfig{})
		},
		newDeviceLoginFlow: func() auth.DeviceLoginFlow {
			return auth.NewTwitchDeviceLogin(auth.DeviceLoginConfig{})
		},
		newLoginContext: context.WithTimeout,
		newLoginCallbackWaiter: func(redirectURI string, expectedState secret.Secret) (loginCallbackWaiter, error) {
			return newLocalLoginCallbackWaiter(redirectURI, expectedState)
		},
		openLoginBrowser:       r.openBrowser,
		browserExitGracePeriod: 500 * time.Millisecond,
	}
	return r
}

// newDoctorDeps wires the doctor seams. The report reads r's environment,
// probe and validator when it runs.
func newDoctorDeps(r *runner) doctorDeps {
	return doctorDeps{
		newDoctorTokenValidator: func() auth.TokenValidator {
			return helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{
				HTTPClient: &http.Client{Timeout: 2 * time.Second},
			})
		},
		doctorReachabilityProbe: doctor.ProbeTwitchIRCReachability,
		buildDoctorReport: func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report {
			return doctor.RunWithOptions(ctx, cfg, doctor.Options{
				Environ:           r.environ,
				ThemeNames:        theme.Names(),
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

// RunContext runs p's command line under ctx and returns its exit code.
func RunContext(ctx context.Context, p Process) int {
	return newRunner(p.Environ).RunContext(ctx, p.Args, p.Stdin, p.Stdout, p.Stderr)
}
