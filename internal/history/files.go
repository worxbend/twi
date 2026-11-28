package history

import (
	"errors"
	"os"

	"github.com/worxbend/twi/internal/privatefs"
)

// historyFiles is the store's private-file rule (ADR 0013). history keeps its
// own user-facing messages, so it composes the policy's single-rule checks.
var historyFiles = privatefs.HistoryPolicy()

func checkFile(path string, required bool) error {
	info, e := os.Lstat(path)
	if os.IsNotExist(e) && !required {
		return nil
	}
	if e != nil {
		return e
	}
	switch {
	case historyFiles.CheckFileType(info) != nil:
		return errors.New("history path must be a regular file, not a symlink")
	case !privatefs.Owned(info):
		return errors.New("history file must belong to current user")
	case historyFiles.CheckFileMode(info.Mode()) != nil:
		return errors.New("history file permissions must be private (0600)")
	}
	return nil
}

// restrictStoreFiles makes the store and its WAL files owner-only.
func restrictStoreFiles(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if e := os.Chmod(path+suffix, 0600); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	return nil
}

// privateDirectory creates a missing store directory, after checking the
// ancestors it would be created under, then validates it.
func privateDirectory(path string) error {
	if e := ancestryError(historyFiles.CheckCreatable(path)); e != nil {
		return e
	}
	if e := os.MkdirAll(path, 0700); e != nil {
		return e
	}
	return validateDirectory(path)
}
func validateDirectory(path string) error {
	if e := ancestryError(historyFiles.CheckAncestry(path)); e != nil {
		return e
	}
	i, e := os.Lstat(path)
	if e != nil {
		return e
	}
	switch {
	case i.Mode()&os.ModeSymlink != 0 || !i.IsDir():
		return errors.New("history directory must not contain symlinks")
	case !privatefs.Owned(i):
		return errors.New("history directory must belong to current user")
	case historyFiles.CheckDirMode(i.Mode()) != nil:
		return errors.New("history directory permissions must be private (0700)")
	}
	return nil
}

// ancestryError gives a privatefs ancestry violation history's message; other
// errors, and nil, pass through.
func ancestryError(e error) error {
	if errors.Is(e, privatefs.ErrInsecure) {
		return errors.New("history directory must not contain symlinks")
	}
	return e
}

// lockWriter takes the store's single-writer lock for the store's lifetime.
// A lock another writer holds is ErrWriterBusy.
func lockWriter(path string) (*privatefs.FileLock, error) {
	lock, e := privatefs.TryLock(path)
	if errors.Is(e, privatefs.ErrLocked) {
		return nil, ErrWriterBusy
	}
	return lock, e
}
