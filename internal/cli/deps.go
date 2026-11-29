package cli

import (
	"context"
	"io"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

// The runner's seams, grouped by the commands that use them. runner embeds
// every group, so r.x still names a seam and a test overrides only the group
// it exercises.

// dataDeps opens the headless chat reader and the producer delivery.
type dataDeps struct {
	openDelivery func(ctx context.Context, cfg config.Config, status credentials.Resolution, settings DeliverySettings) (*producer.Service, error)
	openReader   func(context.Context, ReaderRequest) (*chatservice.Service, error)
}

// credentialDeps opens the default and the named credential stores, and
// revokes saved tokens through tokenEndpoint (zero: Twitch production).
// lockCredentials runs an action holding a store's credential lock, the one
// token refreshes of that store hold.
type credentialDeps struct {
	newCredentialStore      func() (storage.CredentialStore, error)
	newNamedCredentialStore func(string) (storage.CredentialStore, error)
	tokenEndpoint           auth.TokenEndpoint
	lockCredentials         func(ctx context.Context, store storage.CredentialStore, action func() error) error
}

// chatDeps builds the live IRC chat source and runs the TUI over a source.
type chatDeps struct {
	newChatSource                  func(ctx context.Context, cfg config.Config, holder *credentials.Holder, logger debuglog.Logger, credentialStatus credentials.Resolution, recorder livechat.Recorder) (livechat.Source, error)
	newLiveClientOptionsWithHolder func(cfg config.Config, holder *credentials.Holder) app.ClientOptions
	runLiveChat                    func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error
	newLiveTokenValidator          func() auth.TokenValidator
}

// doctorDeps runs the read-only doctor checks.
type doctorDeps struct {
	newDoctorTokenValidator func() auth.TokenValidator
	doctorReachabilityProbe func(context.Context) error
	buildDoctorReport       func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report
}

// loginDeps drives the browser and device logins.
type loginDeps struct {
	newLoginFlow           func() auth.LoginFlow
	newDeviceLoginFlow     func() auth.DeviceLoginFlow
	newLoginContext        func(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc)
	newLoginCallbackWaiter func(redirectURI string, expectedState secret.Secret) (loginCallbackWaiter, error)
	openLoginBrowser       func(context.Context, string) error
	// browserExitGracePeriod is how long openBrowser waits for a freshly launched
	// browser command to fail: xdg-open and open exit immediately on success, so
	// a quick non-zero exit means the handoff failed and must be reported rather
	// than logged as a successful open. A command still running after it is the
	// browser itself, and twi leaves it running.
	browserExitGracePeriod time.Duration
}
