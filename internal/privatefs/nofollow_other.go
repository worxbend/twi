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

// readFlags open a private file for reading.
const readFlags = os.O_RDONLY

// OpenReadNoFollow opens path read-only via OpenNoFollow, failing closed on
// non-unix builds.
func OpenReadNoFollow(path string) (*os.File, error) {
	return OpenNoFollow(path, readFlags, 0)
}

// openRoot fails on non-unix builds, as OpenNoFollow does: a Dir would only
// open private files there (ADR 0013).
func openRoot(path string) (*os.Root, error) {
	return nil, &fs.PathError{Op: "openroot", Path: path, Err: errors.ErrUnsupported}
}

// openSyncDir opens dir for directory syncing on non-unix builds.
func openSyncDir(dir string) (*os.File, error) {
	return os.Open(dir)
}
