package cli

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// runner owns dependency overrides for one invocation. No mutable command factories are shared.
type runner struct {
	producerDelivery               func(context.Context, config.Config, credentialLoadStatus, producerOptions) (*producer.Service, error)
	dataReader                     func(context.Context, dataOptions, automation.Transport) (*chatservice.Service, error)
	account                        string
	newNamedCredentialStore        func(string) (storage.CredentialStore, error)
	newChatSource                  func(ctx context.Context, cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus, recorder livechat.Recorder) (livechat.Source, error)
	newLiveClientOptionsWithHolder func(cfg config.Config, holder *credentialHolder) app.ClientOptions
	runLiveChat                    func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error
	newDoctorTokenValidator        func() auth.TokenValidator
	newLiveTokenValidator          func() auth.TokenValidator
	doctorReachabilityProbe        func(context.Context) error
	environ                        []string // KEY=value process environment; commands read no other
	buildDoctorReport              func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report
	newCredentialStore             func() (storage.CredentialStore, error)
	newLoginFlow                   func() auth.LoginFlow
	newDeviceLoginFlow             func() auth.DeviceLoginFlow
	newLoginContext                func(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc)
	newLoginCallbackWaiter         func(redirectURI string, expectedState secret.Secret) (loginCallbackWaiter, error)
	openLoginBrowser               func(context.Context, string) error
	setupInput                     io.Reader
	// browserExitGracePeriod is how long openBrowser waits for a freshly launched
	// browser command to fail: xdg-open and open exit immediately on success, so
	// a quick non-zero exit means the handoff failed and must be reported rather
	// than logged as a successful open. A command still running after it is the
	// browser itself, and twi leaves it running.
	browserExitGracePeriod time.Duration
}

func newRunner() *runner {
	r := &runner{}
	r.producerDelivery = newProducerDelivery
	r.dataReader = func(ctx context.Context, o dataOptions, transport automation.Transport) (*chatservice.Service, error) {
		return r.makeDataReader(ctx, o, transport)
	}
	r.newNamedCredentialStore = func(name string) (storage.CredentialStore, error) {
		return storage.NewNamedCredentialStore(paths.FromEnviron(r.environ), name)
	}
	r.newChatSource = func(ctx context.Context, cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus, recorder livechat.Recorder) (livechat.Source, error) {
		return livechat.NewIRCSource(ctx, liveIRCTransportFactory(cfg, holder, logger, credentialStatus), channelKeys(cfg.DefaultChannels), recorder, logger)
	}
	r.newLiveClientOptionsWithHolder = newLiveClientOptions
	r.runLiveChat = runClientWithDesktopNotifier
	r.newDoctorTokenValidator = func() auth.TokenValidator {
		return helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{
			HTTPClient: &http.Client{Timeout: 2 * time.Second},
		})
	}
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return r.newDoctorTokenValidator()
	}
	r.doctorReachabilityProbe = doctor.ProbeTwitchIRCReachability
	r.environ = os.Environ()
	r.buildDoctorReport = func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report {
		return doctor.RunWithOptions(ctx, cfg, doctor.Options{
			Environ:           r.environ,
			ConfigLoadError:   cfgErr,
			ReachabilityProbe: r.doctorReachabilityProbe,
			TokenValidator:    r.newDoctorTokenValidator(),
		})
	}
	r.newCredentialStore = func() (storage.CredentialStore, error) {
		return storage.NewDefaultCredentialStore(paths.FromEnviron(r.environ))
	}
	r.newLoginFlow = func() auth.LoginFlow {
		return auth.NewTwitchOAuthLoginFlow(auth.TwitchOAuthLoginFlowConfig{})
	}
	r.newDeviceLoginFlow = func() auth.DeviceLoginFlow {
		return auth.NewTwitchDeviceLogin(auth.DeviceLoginConfig{})
	}
	r.newLoginContext = context.WithTimeout
	r.newLoginCallbackWaiter = func(redirectURI string, expectedState secret.Secret) (loginCallbackWaiter, error) {
		return newLocalLoginCallbackWaiter(redirectURI, expectedState)
	}
	r.openLoginBrowser = r.openBrowser
	r.setupInput = os.Stdin
	r.browserExitGracePeriod = 500 * time.Millisecond
	return r
}
func Run(args []string, stdout, stderr io.Writer) int { return newRunner().Run(args, stdout, stderr) }
func RunContext(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return newRunner().RunContext(ctx, args, stdin, stdout, stderr)
}
