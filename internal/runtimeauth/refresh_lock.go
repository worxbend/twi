package runtimeauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"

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

// withRefreshLock runs action while holding account's cross-process refresh
// lock, so local processes sharing saved credentials refresh one at a time.
func withRefreshLock(ctx context.Context, account string, action func() error) error {
	base, err := paths.System().StateDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, refreshLockNamespace)
	if err := refreshLockFiles.EnsureDir(dir); err != nil {
		return err
	}
	hash := sha256.Sum256([]byte(account))
	return privatefs.WithLock(ctx, dir, hex.EncodeToString(hash[:])+".lock", action)
}
