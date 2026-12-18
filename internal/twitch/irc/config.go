package irc

import (
	"context"
	"log/slog"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
)

// DebugLogger is the debug log the client writes curated records to, and
// the redaction the client adds each token it learns to; debuglog.Logger is
// the one twi passes. A nil one logs nothing.
type DebugLogger interface {
	Log(ctx context.Context, event string, attrs ...slog.Attr)
	AddSecrets(secrets ...secret.Secret)
}

type noDebugLog struct{}

func (noDebugLog) Log(context.Context, string, ...slog.Attr) {}
func (noDebugLog) AddSecrets(...secret.Secret)               {}

// Config contains the credentials and channels needed to open a Twitch IRC
// session. OAuthToken must be an IRC token with the oauth: prefix.
type Config struct {
	// ValidateOAuth performs bounded hourly token maintenance when supplied.
	// Only an error that wraps twitch.ErrAuthFailed ends the session; any
	// other is logged as transient and checked again at the next interval.
	ValidateOAuth      func(context.Context) error
	ValidationInterval time.Duration
	// RefreshOAuth asks the shared account owner for new tokens after Twitch
	// rejects the login. Leave it nil when the credentials cannot be
	// refreshed: without it an authentication rejection is final.
	RefreshOAuth func(context.Context, time.Time) (auth.RefreshResult, error)
	// ReservePermit overrides local process quota coordination for embedded callers and tests.
	ReservePermit func(context.Context, string, string) error
	// Quota coordinates send permits, connection permits and channel leases
	// with other local processes. Nil means sendquota.Default().
	Quota      *sendquota.Store
	Username   string
	OAuthToken string
	// Secrets are credentials the client never sends, such as the refresh
	// token and client secret, that logs and warnings must still redact.
	Secrets     []secret.Secret
	Channels    []string
	Buffer      int
	Now         func() time.Time
	DebugLogger DebugLogger
	// OnOAuthRefresh is called after a successful auth refresh and before the
	// replacement IRC session connects. Callback errors are reported as
	// redacted warnings and do not prevent reconnect with the refreshed token.
	OnOAuthRefresh func(context.Context, auth.RefreshResult) error
	// Test-only seams; nil uses the managed session and Quota.ReserveChannels.
	sessionFactory  sessionFactory
	reserveChannels channelReserver
}
