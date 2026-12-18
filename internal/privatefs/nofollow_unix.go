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

// readFlags open a private file for reading. O_NONBLOCK makes a FIFO fail
// fast on Stat/CheckFileType instead of blocking for a writer.
const readFlags = os.O_RDONLY | syscall.O_NONBLOCK

// OpenReadNoFollow opens path read-only without following a symlink, with
// readFlags.
func OpenReadNoFollow(path string) (*os.File, error) {
	return OpenNoFollow(path, readFlags, 0)
}

// openRoot opens the directory a Dir holds.
func openRoot(path string) (*os.Root, error) { return os.OpenRoot(path) }

// openSyncDir opens dir without following a symlink at the final path component.
func openSyncDir(dir string) (*os.File, error) {
	return OpenNoFollow(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
}
