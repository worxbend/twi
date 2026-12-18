package privatefs

import (
	"errors"
	"os"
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
