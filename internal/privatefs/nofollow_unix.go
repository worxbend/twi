//go:build unix

package privatefs

import (
	"io/fs"
	"os"
	"syscall"
)

// OpenNoFollow opens path with flag and perm, failing (ELOOP) instead of
// following a symlink at the final path component.
func OpenNoFollow(path string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
}

// OpenReadNoFollow opens path read-only without following a symlink and with
// O_NONBLOCK so a FIFO fails fast on Stat/CheckFileType instead of blocking
// for a writer.
func OpenReadNoFollow(path string) (*os.File, error) {
	return OpenNoFollow(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// openSyncDir opens dir without following a symlink at the final path component.
func openSyncDir(dir string) (*os.File, error) {
	return OpenNoFollow(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
}
