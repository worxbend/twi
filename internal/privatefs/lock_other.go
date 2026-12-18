//go:build !unix

package privatefs

import (
	"context"
	"errors"
	"fmt"
)

// Lock fails on non-unix builds, which have no flock (ADR 0013).
func Lock(_ context.Context, path string) (*FileLock, error) {
	return nil, unsupportedLock(path)
}

// TryLock fails on non-unix builds, which have no flock (ADR 0013).
func TryLock(path string) (*FileLock, error) {
	return nil, unsupportedLock(path)
}

// LockHeld fails on non-unix builds, which have no flock (ADR 0013).
func LockHeld(path string) (bool, error) {
	return false, unsupportedLock(path)
}

// Lock fails on non-unix builds, which have no flock (ADR 0013).
func (d *Dir) Lock(_ context.Context, name string) (*FileLock, error) {
	return nil, unsupportedLock(d.join(name))
}

// LockHeld fails on non-unix builds, which have no flock (ADR 0013).
func (d *Dir) LockHeld(name string) (bool, error) {
	return false, unsupportedLock(d.join(name))
}

// Unlock closes the lock file. Non-unix builds never hand out a FileLock.
func (l *FileLock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	return file.Close()
}

func unsupportedLock(path string) error {
	return fmt.Errorf("lock %s: %w", path, errors.ErrUnsupported)
}
