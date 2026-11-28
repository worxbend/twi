package debuglog

import (
	"regexp"
	"sync"

	"github.com/worxbend/twi/internal/auth"
)

// oauthHeaderPattern catches the token in Twitch's "Authorization: OAuth <token>"
// header. It is anchored on the header name on purpose: a bare "OAuth \S+"
// would also eat the next word of prose such as "OAuth token invalid", which
// runtimeauth writes and which is worth keeping readable.
var oauthHeaderPattern = regexp.MustCompile(`(?i)(authorization:\s*oauth\s+)[^\s"'&?]+`)

// secretSet is the explicit secrets a Logger redacts, shared by every copy of
// that Logger.
//
// It is shared because secrets arrive after the logger is handed out: a token
// refresh mid-session mints new tokens, and every copy taken before it -- the
// IRC transport keeps its own -- must redact them too. Secrets are only ever
// added. An old token stays redacted after rotation, since it can still
// appear in a late error.
type secretSet struct {
	mu       sync.RWMutex
	redactor auth.Redactor
}

func newSecretSet(secrets ...auth.Secret) *secretSet {
	return &secretSet{redactor: auth.NewRedactor(secrets...)}
}

// add registers secrets for redaction. A nil set ignores them; it belongs to
// a disabled logger, which writes nothing.
func (s *secretSet) add(secrets ...auth.Secret) {
	if s == nil || len(secrets) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.redactor = s.redactor.With(secrets...)
}

// redact removes the registered secrets and the known credential patterns. A
// nil set still applies the patterns.
func (s *secretSet) redact(value string) string {
	value = s.currentRedactor().Redact(value)
	return oauthHeaderPattern.ReplaceAllString(value, "${1}"+Redacted)
}

// currentRedactor returns a snapshot that is safe to use after the lock is
// released: add replaces the redactor through Redactor.With, which builds a
// new secret list instead of changing the old one.
func (s *secretSet) currentRedactor() auth.Redactor {
	if s == nil {
		return auth.Redactor{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.redactor
}
