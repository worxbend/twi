//go:build unix

package privatefs

import (
	"io/fs"
	"os"
	"syscall"
)

// Owned reports whether the effective user owns the file info describes.
func Owned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}
