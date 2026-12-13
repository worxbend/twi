//go:build !unix

package privatefs

import (
	"errors"
	"io/fs"
	"os"
)

// OpenNoFollow fails on non-unix builds: they have no no-follow open, so a
// private file cannot be opened safely (ADR 0013).
func OpenNoFollow(path string, _ int, _ fs.FileMode) (*os.File, error) {
	return nil, &fs.PathError{Op: "open", Path: path, Err: errors.ErrUnsupported}
}

// OpenReadNoFollow opens path read-only via OpenNoFollow, failing closed on
// non-unix builds.
func OpenReadNoFollow(path string) (*os.File, error) {
	return OpenNoFollow(path, os.O_RDONLY, 0)
}

// openSyncDir opens dir for directory syncing on non-unix builds.
func openSyncDir(dir string) (*os.File, error) {
	return os.Open(dir)
}
