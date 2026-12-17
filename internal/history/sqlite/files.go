package sqlite

import (
	"errors"
	"os"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/privatefs"
)

// historyFiles is the store's private-file rule (ADR 0013). history keeps its
// own user-facing messages, so it composes the policy's single-rule checks.
var historyFiles = privatefs.HistoryPolicy()

// insecureFileError keeps history's user-facing private-file message while
// preserving privatefs.ErrInsecure and LocalFailure() for callers.
type insecureFileError string

func (e insecureFileError) Error() string      { return string(e) }
func (e insecureFileError) Unwrap() error      { return privatefs.ErrInsecure }
func (e insecureFileError) LocalFailure() bool { return true }

// restrictStoreFiles makes the store and its WAL files owner-only through
// no-follow file descriptors so symlinks or non-regular files are never chmodded.
func restrictStoreFiles(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := restrictRegularFile(path + suffix); err != nil {
			return err
		}
	}
	return nil
}

func restrictRegularFile(path string) error {
	file, err := privatefs.OpenReadNoFollow(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return insecureFileError("history path must be a regular file, not a symlink")
	}
	return file.Chmod(0o600)
}

// privateDirectory creates a missing store directory, after checking the
// ancestors it would be created under, then validates it.
func privateDirectory(path string) error {
	if err := ancestryError(historyFiles.CheckCreatable(path)); err != nil {
		return err
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return validateDirectory(path)
}
func validateDirectory(path string) error {
	if err := ancestryError(historyFiles.CheckAncestry(path)); err != nil {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	switch {
	case i.Mode()&os.ModeSymlink != 0 || !i.IsDir():
		return insecureFileError("history directory must not contain symlinks")
	case !privatefs.Owned(i):
		return insecureFileError("history directory must belong to current user")
	case historyFiles.CheckDirMode(i.Mode()) != nil:
		return insecureFileError("history directory permissions must be private (0700)")
	}
	return nil
}

// ancestryError gives a privatefs ancestry violation history's message; other
// errors, and nil, pass through.
func ancestryError(err error) error {
	if errors.Is(err, privatefs.ErrInsecure) {
		return insecureFileError("history directory must not contain symlinks")
	}
	return err
}

// lockWriter takes the store's single-writer lock for the store's lifetime.
// A lock another writer holds is ErrWriterBusy.
func lockWriter(path string) (*privatefs.FileLock, error) {
	lock, err := privatefs.TryLock(path)
	if errors.Is(err, privatefs.ErrLocked) {
		return nil, history.ErrWriterBusy
	}
	return lock, err
}
