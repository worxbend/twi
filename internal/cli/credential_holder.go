package cli

import (
	"sync"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/debuglog"
)

// credentialHolder is the current Twitch credentials for the process.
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
type credentialHolder struct {
	mu    sync.RWMutex
	creds auth.Credential
	// debugLog learns each refreshed token before it is stored (SEC-005).
	debugLog debuglog.Logger
}

// current returns a snapshot of the live credentials.
func (h *credentialHolder) current() auth.Credential {
	if h == nil {
		return auth.Credential{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.creds
}

// applyRefresh records freshly minted tokens; see
// auth.Credential.WithRotatedTokens for why an empty token is ignored.
func (h *credentialHolder) applyRefresh(refreshed auth.RefreshResult) {
	if h == nil {
		return
	}
	h.debugLog.AddSecrets(refreshed.AccessToken, refreshed.RefreshToken)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.creds = h.creds.WithRotatedTokens(refreshed)
}

// tokenSource returns an accessor for the current access token, suitable for
// a Helix client's OAuthTokenSource. A nil holder yields nil, which leaves
// those clients on their static configured token.
func (h *credentialHolder) tokenSource() func() string {
	if h == nil {
		return nil
	}
	return func() string { return h.current().Access.Reveal() }
}
