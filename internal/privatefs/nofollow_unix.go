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
