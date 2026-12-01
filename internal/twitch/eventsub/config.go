package eventsub

import (
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/sendquota"
)

type Channel struct{ Login, ID string }

type Config struct {
	Scopes            []auth.Scope
	ModeratorChannels []string
	UserID            string
	AccountLogin      string
	Channels          []Channel
	ExcludedChannels  []string
	// Subscriber creates the session's subscriptions over Helix.
	Subscriber SubscriptionCreator
	URL        string
	// HTTPClient dials the WebSocket. Nil means a 15s-timeout client.
	HTTPClient     *http.Client
	Buffer         int
	ConnectTimeout time.Duration
	// Now stamps connection events. Nil means time.Now.
	Now func() time.Time
	// Quota coordinates join permits and channel leases with other local
	// processes. Nil means sendquota.Default().
	Quota *sendquota.Store
}
