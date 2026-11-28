package privatefs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// ErrLocked reports that TryLock found the lock held by another holder.
var ErrLocked = errors.New("private lock is held")

// FileLock is an exclusive cross-process lock on a private lock file. Lock and
// TryLock create the file 0600 if missing; it must be a regular file owned by
// the effective user with no group or other bit, and a symlink is never
// followed. Unlock releases it.
type FileLock struct {
	file *os.File
}

// WithLock runs fn while holding Lock on the file dir/name. A held lock is
// retried until ctx is done. Callers check dir first (Policy.EnsureDir).
func WithLock(ctx context.Context, dir, name string, fn func() error) error {
	lock, err := Lock(ctx, filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Unlock() }() // fn's result wins; closing the file releases the lock anyway
	return fn()
}
