package sendquota

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/paths"
)

// Journal namespaces: one directory under the Store root for each concern.
const (
	sendPermitNamespace       = "send-quota"
	connectionPermitNamespace = "connection-quota"
	channelLeaseNamespace     = "channel-leases"
)

// Store coordinates send permits, IRC connection permits and channel leases
// across local processes, through private journals under one state root.
// Every process that shares a root shares its limits.
type Store struct {
	// root holds one directory per namespace. Empty means twi's state
	// directory, resolved at each use, so a missing one fails the call that
	// needs it rather than the construction of a client that might not.
	root string
	// env resolves the state directory when root is empty; the zero Env is
	// the running process's.
	env paths.Env
	now func() time.Time
}

// Default returns the Store under twi's state directory on the wall clock.
func Default() *Store { return NewStore("", nil) }

// NewEnvStore returns the Store under env's state directory on the wall
// clock, resolved at each use as Default's is.
func NewEnvStore(env paths.Env) *Store {
	store := NewStore("", nil)
	store.env = env
	return store
}

// NewStore returns a Store under root that reads the time from now. An empty
// root means twi's state directory; a nil now means time.Now.
func NewStore(root string, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{root: root, now: now}
}

// dir returns the journal directory for namespace.
func (s *Store) dir(namespace string) (string, error) {
	var root string
	var env paths.Env
	if s != nil {
		root = s.root
		env = s.env
	}
	if root == "" {
		base, err := env.OrSystem().StateDir()
		if err != nil {
			return "", err
		}
		root = base
	}
	return filepath.Join(root, namespace), nil
}

// clock is the Store's current time in UTC, the form journals record.
func (s *Store) clock() time.Time {
	if s == nil || s.now == nil {
		return time.Now().UTC()
	}
	return s.now().UTC()
}

// accountJournalPath names account's journal in dir by its SHA-256, so the
// file name reveals nothing about the account. Account names are folded to
// lowercase so mixed-case spellings share one quota journal.
func accountJournalPath(dir, account string) string {
	hash := sha256.Sum256([]byte(strings.ToLower(account)))
	return filepath.Join(dir, hex.EncodeToString(hash[:]))
}

// sleepCtx waits for delay, or returns ctx's error if ctx ends first.
func sleepCtx(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
