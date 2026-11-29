package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// runner owns dependency overrides for one invocation. No mutable command factories are shared.
type runner struct {
	environ    []string // KEY=value process environment; commands read no other
	setupInput io.Reader
	// produceAccount is the --account runProduce selected (see selectAccount).
	produceAccount string
	dataDeps
	credentialDeps
	chatDeps
	doctorDeps
	loginDeps
}

// newRunner wires the production seams. Each default reads r when called,
// not when built, so a test may replace r.environ or another seam after
// newRunner returns.
func newRunner() *runner {
	r := &runner{environ: os.Environ(), setupInput: os.Stdin}
	r.dataDeps = dataDeps{
		producerDelivery: newProducerDelivery,
		dataReader: func(ctx context.Context, o dataOptions, transport automation.Transport) (*chatservice.Service, error) {
			return r.makeDataReader(ctx, o, transport)
		},
	}
	r.credentialDeps = credentialDeps{
		newCredentialStore: func() (storage.CredentialStore, error) {
			return storage.NewDefaultCredentialStore(paths.FromEnviron(r.environ))
		},
		newNamedCredentialStore: func(name string) (storage.CredentialStore, error) {
			return storage.NewNamedCredentialStore(paths.FromEnviron(r.environ), name)
		},
	}
	r.chatDeps = chatDeps{
		newChatSource: func(ctx context.Context, cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus, recorder livechat.Recorder) (livechat.Source, error) {
			return livechat.NewIRCSource(ctx, liveIRCTransportFactory(cfg, holder, logger, credentialStatus), channelKeys(cfg.DefaultChannels), recorder, logger)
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
				ConfigLoadError:   cfgErr,
				ReachabilityProbe: r.doctorReachabilityProbe,
				TokenValidator:    r.newDoctorTokenValidator(),
			})
		},
	}
}

func Run(args []string, stdout, stderr io.Writer) int { return newRunner().Run(args, stdout, stderr) }
func RunContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return newRunner().RunContext(ctx, args, stdin, stdout, stderr)
}
