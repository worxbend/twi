//go:build unix

package debuglog

import (
	"errors"
	"os"
	"syscall"

	"github.com/worxbend/twi/internal/privatefs"
)

// openCreate makes the kernel refuse the open outright if the final path
// component is a symlink, which is the guarantee this platform can give.
func openCreate(path string) (*os.File, error) {
	return privatefs.OpenNoFollow(path, createFlags, fileMode)
}

// openAppend adds O_NONBLOCK on top of the no-follow open, so reopening a path
// that turned out to be a FIFO returns rather than blocking forever waiting
// for a reader.
func openAppend(path string) (*os.File, error) {
	return privatefs.OpenNoFollow(path, appendFlags|syscall.O_NONBLOCK, 0)
}

// checkBeforeReopen does nothing here: O_NOFOLLOW already refuses a symlink
// at open time, which is stronger than any check this could make beforehand,
// because nothing can change between the check and the open.
func (logFile) checkBeforeReopen() error { return nil }

func openErrorIsSymlink(err error) bool {
	return errors.Is(err, syscall.ELOOP)
}
