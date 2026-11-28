package privatefs

import (
	"context"
	"path/filepath"
)

// WithLock runs fn while holding an exclusive cross-process lock on the file
// dir/name. The lock file is created 0600 if missing and must be a regular
// file owned by the effective user with no group or other bit; a symlink is
// never followed. A held lock is retried until ctx is done. Callers check dir
// first (Policy.EnsureDir).
func WithLock(ctx context.Context, dir, name string, fn func() error) error {
	unlock, err := acquireLock(ctx, filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}
