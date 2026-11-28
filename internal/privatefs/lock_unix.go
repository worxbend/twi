//go:build unix

package privatefs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// lockRetry is how often acquireLock retries a lock another holder has.
const lockRetry = 20 * time.Millisecond

func acquireLock(ctx context.Context, path string) (func(), error) {
	file, err := openLockFile(path)
	if err != nil {
		return nil, err
	}
	fd := int(file.Fd())
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = file.Close() }, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			_ = file.Close()
			return nil, err
		}
		if err := waitForRetry(ctx); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
}

// openLockFile opens or creates a lock file without following a symlink and
// checks the opened file: regular, owned, no group or other bit.
func openLockFile(path string) (*os.File, error) {
	file, err := OpenNoFollow(path, os.O_CREATE|os.O_RDWR, 0o600)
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
