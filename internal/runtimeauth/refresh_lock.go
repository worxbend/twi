package runtimeauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/privatefs"
)

// refreshLockNamespace is the state subdirectory that holds the refresh locks.
const refreshLockNamespace = "auth-lock"

// refreshLockFiles is the private-file rule for the refresh lock directory:
// history's rule (ADR 0013), named for messages.
var refreshLockFiles = func() privatefs.Policy {
	policy := privatefs.HistoryPolicy()
	policy.Label = "OAuth refresh lock"
	return policy
}()

// lockKey names the cross-process lock of current's refreshes: the store's
// when configured, else one per client and login.
func (m *Manager) lockKey(current auth.TokenCredentials) string {
	if m.config.LockKey != "" {
		return m.config.LockKey
	}
	return current.ClientID + ":" + strings.ToLower(current.Username)
}

// withRefreshLock runs action while holding the cross-process refresh lock
// named key under the configured state directory, so local processes sharing
// saved credentials refresh one at a time.
func (m *Manager) withRefreshLock(ctx context.Context, key string, action func() error) error {
	return WithCredentialLock(ctx, m.config.Env.OrSystem(), key, action)
}

// localLockError marks a local state-directory or lock-file setup error as a
// local failure so callers classify it as exitLocalIO / OutcomeLocalFailure.
type localLockError struct {
	err error
}

func (e localLockError) Error() string      { return e.err.Error() }
func (e localLockError) Unwrap() error      { return e.err }
func (e localLockError) LocalFailure() bool { return true }

func wrapLocalLockError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return localLockError{err: err}
}

// WithCredentialLock runs action while holding the cross-process lock named
// key under env's state directory, waiting for it until ctx is done. A
// manager whose Config.LockKey is key refreshes under it; `twi login` and
// `twi logout` hold it around reading and writing that store.
func WithCredentialLock(ctx context.Context, env paths.Env, key string, action func() error) error {
	base, err := env.StateDir()
	if err != nil {
		return wrapLocalLockError(err)
	}
	dir := filepath.Join(base, refreshLockNamespace)
	if err := refreshLockFiles.EnsureDir(dir); err != nil {
		return wrapLocalLockError(err)
	}
	hash := sha256.Sum256([]byte(key))
	lock, err := privatefs.Lock(ctx, filepath.Join(dir, hex.EncodeToString(hash[:])+".lock"))
	if err != nil {
		return wrapLocalLockError(err)
	}
	defer func() { _ = lock.Unlock() }()
	return action()
}
