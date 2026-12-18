package irc

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
)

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
	DebugLogger debuglog.Logger
	// OnOAuthRefresh is called after a successful auth refresh and before the
	// replacement IRC session connects. Callback errors are reported as
	// redacted warnings and do not prevent reconnect with the refreshed token.
	OnOAuthRefresh func(context.Context, auth.RefreshResult) error
	// Test-only seams; nil uses the managed session and Quota.ReserveChannels.
	sessionFactory  sessionFactory
	reserveChannels channelReserver
}
