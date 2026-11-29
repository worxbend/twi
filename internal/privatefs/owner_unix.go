//go:build unix

package privatefs

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// Owned reports whether the effective user owns the file info describes.
func Owned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

// ownedByUserOrRoot reports whether the effective user or root owns the file
// info describes.
func ownedByUserOrRoot(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == 0 || stat.Uid == uint32(os.Geteuid()))
}

// withChownHint appends to an owner error the chown that gives path to the
// effective user. Only root can run it, hence sudo. The path is not redacted,
// as in withChmodHint.
func withChownHint(err error, path string) error {
	return fmt.Errorf("%w; run: sudo chown %d %q", err, os.Geteuid(), path)
}
