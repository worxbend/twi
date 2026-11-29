package credentials

import (
	"sync"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// SecretSink learns secrets it must redact from then on. debuglog.Logger is
// one.
type SecretSink interface {
	AddSecrets(...secret.Secret)
}

// Holder is the current Twitch credentials for the process.
//
// It exists because a refresh rotates both tokens, and everything that had
// copied the old ones is then holding credentials Twitch has invalidated. The
// IRC transport factory used to close over a config.Config by value, so
// ctrl+r -- the key the UI tells you to press when chat drops -- rebuilt the
// client with the pre-refresh access token and the already-rotated refresh
// token. The documented recovery path was the thing that made the session
// unrecoverable, and the only way back was restarting twi.
//
// Reads take an RLock and happen once per connection attempt, so contention is
// irrelevant; correctness across the refresh is the whole point.
type Holder struct {
	mu    sync.RWMutex
	creds auth.Credential
	// secrets learns each refreshed token before it is stored (SEC-005).
	secrets SecretSink
}

// NewHolder returns a holder of creds. secrets, when not nil, learns every
// token a refresh installs.
func NewHolder(creds auth.Credential, secrets SecretSink) *Holder {
	return &Holder{creds: creds, secrets: secrets}
}

// Current returns a snapshot of the live credentials.
func (h *Holder) Current() auth.Credential {
	if h == nil {
		return auth.Credential{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.creds
}

// ApplyRefresh records freshly minted tokens; see
// auth.Credential.WithRotatedTokens for why an empty token is ignored.
func (h *Holder) ApplyRefresh(refreshed auth.RefreshResult) {
	if h == nil {
		return
	}
	if h.secrets != nil {
		h.secrets.AddSecrets(refreshed.AccessToken, refreshed.RefreshToken)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.creds = h.creds.WithRotatedTokens(refreshed)
}

// TokenSource returns an accessor for the current access token, suitable for
// a Helix client's OAuthTokenSource. A nil holder yields nil, which leaves
// those clients on their static configured token.
func (h *Holder) TokenSource() func() string {
	if h == nil {
		return nil
	}
	return func() string { return h.Current().Access.Reveal() }
}
