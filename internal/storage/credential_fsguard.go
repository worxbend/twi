package storage

import (
	"fmt"
	"io/fs"
	"os"
)

// validateCredentialFileType rejects a symlink or non-regular credential file
// without judging its mode, so delete and replace still work on a too-open
// file: removing it or installing a 0600 file over it is the safe outcome.
func validateCredentialFileType(info fs.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: credential file is a symlink", ErrInsecureCredentialPermissions)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: credential file is not a regular file", ErrInsecureCredentialPermissions)
	}
	return nil
}

// withChmodHint appends the chmod that fixes a mode error at path. It returns
// nil for a nil err. Callers wrap the result with credentialOperationError,
// which redacts the whole message, path included.
func withChmodHint(err error, path string, want fs.FileMode) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w; run: chmod %o %q", err, want, path)
}
