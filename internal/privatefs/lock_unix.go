//go:build unix

package privatefs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// lockRetry is how often Lock retries a lock another holder has.
const lockRetry = 20 * time.Millisecond

// Lock takes the lock on path, retrying a lock another holder has until ctx
// is done.
func Lock(ctx context.Context, path string) (*FileLock, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file, err := openLockFile(path, os.O_CREATE)
	if err != nil {
		return nil, err
	}
	for {
		err := flockNonBlocking(file)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return lockResult(file, err)
		}
		if err := waitForRetry(ctx); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

// TryLock takes the lock on path without waiting. A lock another holder has
// fails with ErrLocked.
func TryLock(path string) (*FileLock, error) {
	file, err := openLockFile(path, os.O_CREATE)
	if err != nil {
		return nil, err
	}
	err = flockNonBlocking(file)
	if errors.Is(err, unix.EWOULDBLOCK) {
		err = fmt.Errorf("%w: %s", ErrLocked, path)
	}
	return lockResult(file, err)
}

// LockHeld reports whether another holder has the lock on the existing lock
// file at path. A missing file is not held; the file is never created.
func LockHeld(path string) (bool, error) {
	file, err := openLockFile(path, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	return probeLock(file)
}

// LockHeld reports, as LockHeld does, whether another holder has the lock on
// name, an existing lock file in d. The file probed must be the entry in d;
// one removed since the open is not held.
func (d *Dir) LockHeld(name string) (bool, error) {
	file, err := openLockFile(d.join(name), 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	if err := d.holds(name, file); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return probeLock(file)
}

// probeLock reports whether another holder has the lock on file, releasing
// the lock when it was free.
func probeLock(file *os.File) (bool, error) {
	err := flockNonBlocking(file)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	_ = flockRetry(file, unix.LOCK_UN) // the deferred Close releases it too
	return false, nil
}

// Unlock releases the lock and closes its file. It is safe on a nil, zero, or
// already-unlocked FileLock.
func (l *FileLock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
	}
	file := l.file
	l.file = nil
	unlockErr := flockRetry(file, unix.LOCK_UN)
	closeErr := file.Close()
	return errors.Join(unlockErr, closeErr)
}

// openLockFile opens a lock file read-write with the extra flag (os.O_CREATE
// or 0) without following a symlink, and checks the opened file: regular,
// owned, no group or other bit.
func openLockFile(path string, flag int) (*os.File, error) {
	file, err := OpenNoFollow(path, flag|os.O_RDWR|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || !Owned(info) || GroupOrOtherReadable(info.Mode()) {
		_ = file.Close()
		return nil, fmt.Errorf("%w: lock file must be a private regular file: %s", ErrInsecure, path)
	}
	return file, nil
}

func flockNonBlocking(file *os.File) error {
	return flockRetry(file, unix.LOCK_EX|unix.LOCK_NB)
}

func flockRetry(file *os.File, how int) error {
	for {
		err := unix.Flock(int(file.Fd()), how)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// lockResult wraps file as a held lock, or closes it when taking the lock
// failed with err.
func lockResult(file *os.File, err error) (*FileLock, error) {
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return &FileLock{file: file}, nil
}

func waitForRetry(ctx context.Context) error {
	timer := time.NewTimer(lockRetry)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
