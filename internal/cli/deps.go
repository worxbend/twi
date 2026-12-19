package cli

import (
	"context"
	"io"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli/historycmd"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
)

// Dependencies are the adapters the commands run on. internal/bootstrap
// builds them; cli constructs no transport, Twitch API client or SQLite
// store itself (ADR 0011).
type Dependencies struct {
	// NewReader builds the headless chat reader req selects, over cfg's
	// credentials as status resolved them.
	NewReader func(cfg config.Config, status credentials.Resolution, req ReaderRequest) (*chatservice.Service, error)
	// OpenDelivery validates cfg's credentials and opens the producer
	// delivery settings select.
	OpenDelivery func(ctx context.Context, cfg config.Config, status credentials.Resolution, settings DeliverySettings) (*producer.Service, error)
	// NewChatAuth builds the live IRC chat's one token manager over cfg's
	// credentials as status resolved them; secrets learns each token it
	// installs before it installs it. The chat's transports, its Twitch API
	// features and an --allow-send delivery share it (ADR 0010).
	NewChatAuth func(cfg config.Config, status credentials.Resolution, secrets credentials.SecretSink) *runtimeauth.Manager
	// NewChatTransport builds the live chat's IRC transports from the
	// credentials manager has when each one connects.
	NewChatTransport func(cfg config.Config, manager *runtimeauth.Manager, logger debuglog.Logger) livechat.ChatTransportFactory
	// NewLiveClientOptions builds the chat UI's Twitch API features over
	// token, which returns the session's current access token.
	NewLiveClientOptions func(cfg config.Config, token func() string) app.ClientOptions
	// NewTokenValidator checks a token for doctor and live chat.
	NewTokenValidator func() auth.TokenValidator
	// Notifier shows the chat UI's system notifications.
	Notifier app.SystemNotifier
	// OpenHistoryReader opens the local history at path read-only;
	// OpenHistoryWriter opens or creates it as its one writer, and
	// OpenExistingHistoryWriter opens it as its writer without creating it.
	// An empty path is the default store. ctx bounds each open, including
	// the schema upgrade a writer open runs.
	OpenHistoryReader         func(ctx context.Context, path string) (HistoryReadStore, error)
	OpenHistoryWriter         func(ctx context.Context, path string) (HistoryWriteStore, error)
	OpenExistingHistoryWriter func(ctx context.Context, path string) (HistoryWriteStore, error)
	// OpenHistorySessions opens the local history at path read-only to list
	// its recorder sessions. BackupHistory copies it into the new private
	// file to while holding its writer lock (twi history backup).
	OpenHistorySessions func(ctx context.Context, path string) (HistorySessionStore, error)
	BackupHistory       func(ctx context.Context, path, to string) (history.BackupReport, error)
	// OpenCredentialStore opens account's credential store under env, the
	// default store when empty; ListAccounts lists env's named accounts and
	// reports each entry it left out, naming the entry, in skipped.
	OpenCredentialStore func(env paths.Env, account string) (credentials.Store, error)
	ListAccounts        func(env paths.Env) (names []string, skipped []error, err error)
}

// HistoryReadStore is what the history readers use of a store opened
// read-only, HistoryWriteStore what capture and maintenance use of the
// store's one writer, and HistorySessionStore what `twi history sessions`
// uses. cli/historycmd defines them.
type (
	HistoryReadStore    = historycmd.ReadStore
	HistoryWriteStore   = historycmd.WriteStore
	HistorySessionStore = historycmd.SessionStore
)

// The runner's seams, grouped by the commands that use them. runner embeds
// every group, so r.x still names a seam and a test overrides only the group
// it exercises.

// dataDeps opens the headless chat reader and the producer delivery.
// openReader resolves a request's config and credentials, then newReader
// builds the reader over them.
type dataDeps struct {
	openDelivery func(ctx context.Context, cfg config.Config, status credentials.Resolution, settings DeliverySettings) (*producer.Service, error)
	openReader   func(context.Context, ReaderRequest) (*chatservice.Service, error)
	newReader    func(cfg config.Config, status credentials.Resolution, req ReaderRequest) (*chatservice.Service, error)
}

// historyDeps opens and backs up the local history store.
type historyDeps struct {
	openHistoryReader         func(ctx context.Context, path string) (HistoryReadStore, error)
	openHistoryWriter         func(ctx context.Context, path string) (HistoryWriteStore, error)
	openExistingHistoryWriter func(ctx context.Context, path string) (HistoryWriteStore, error)
	openHistorySessions       func(ctx context.Context, path string) (HistorySessionStore, error)
	backupHistory             func(ctx context.Context, path, to string) (history.BackupReport, error)
	maintenanceInterval       time.Duration
}

// credentialDeps opens and lists the credential stores, and revokes saved
// tokens through tokenEndpoint (zero: Twitch production).
// lockCredentials runs an action holding a store's credential lock, the one
// token refreshes of that store hold.
type credentialDeps struct {
	newCredentialStore      func() (credentials.Store, error)
	newNamedCredentialStore func(string) (credentials.Store, error)
	listAccounts            func(paths.Env) ([]string, []error, error)
	tokenEndpoint           auth.TokenEndpoint
	lockCredentials         func(ctx context.Context, store credentials.Store, action func() error) error
}

// chatDeps builds the live IRC chat's token manager and source and runs the
// TUI over a source. notifier is the system notifier the TUI gets unless a
// caller chose one.
type chatDeps struct {
	notifier              app.SystemNotifier
	newChatAuth           func(cfg config.Config, status credentials.Resolution, secrets credentials.SecretSink) *runtimeauth.Manager
	newChatSource         func(ctx context.Context, cfg config.Config, manager *runtimeauth.Manager, logger debuglog.Logger, recorder livechat.Recorder) (livechat.Source, error)
	newLiveClientOptions  func(cfg config.Config, token func() string) app.ClientOptions
	runLiveChat           func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error
	newLiveTokenValidator func() auth.TokenValidator
}

// doctorDeps runs the read-only doctor checks.
type doctorDeps struct {
	newDoctorTokenValidator func() auth.TokenValidator
	doctorReachabilityProbe doctor.ReachabilityProbe
	buildDoctorReport       func(ctx context.Context, cfg config.Config, cfgErr error) doctor.Report
}

// loginDeps drives the browser and device logins.
type loginDeps struct {
	newLoginFlow           func() auth.LoginFlow
	newDeviceLoginFlow     func() auth.DeviceLoginFlow
	newLoginContext        func(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc)
	newLoginCallbackWaiter func(redirectURI string, expectedState secret.Secret) (credentials.CallbackWaiter, error)
	openLoginBrowser       func(context.Context, string) error
	// browserExitGracePeriod is how long openBrowser waits for a freshly launched
	// browser command to fail: xdg-open and open exit immediately on success, so
	// a quick non-zero exit means the handoff failed and must be reported rather
	// than logged as a successful open. A command still running after it is the
	// browser itself, and twi leaves it running.
	browserExitGracePeriod time.Duration
}

// withNotifier gives the chat shell the dependencies' system notifier unless
// the caller already chose one.
func (d chatDeps) withNotifier(opts app.ClientOptions) app.ClientOptions {
	if opts.SystemNotifier == nil {
		opts.SystemNotifier = d.notifier
	}
	return opts
}
