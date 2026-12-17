package debuglog

import (
	"sync"

	"github.com/worxbend/twi/internal/secret"
)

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
	redactor secret.Redactor
}

func newSecretSet(secrets ...secret.Secret) *secretSet {
	return &secretSet{redactor: secret.NewRedactor(secrets...)}
}

// add registers secrets for redaction. A nil set ignores them; it belongs to
// a disabled logger, which writes nothing.
func (s *secretSet) add(secrets ...secret.Secret) {
	if s == nil || len(secrets) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.redactor = s.redactor.With(secrets...)
}

// redact removes terminal controls, registered secrets, and known credential
// patterns. A nil set still applies control stripping and the patterns.
func (s *secretSet) redact(value string) string {
	return s.currentRedactor().RedactDisplay(value)
}

// currentRedactor returns a snapshot that is safe to use after the lock is
// released: add replaces the redactor through Redactor.With, which builds a
// new secret list instead of changing the old one.
func (s *secretSet) currentRedactor() secret.Redactor {
	if s == nil {
		return secret.Redactor{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.redactor
}
