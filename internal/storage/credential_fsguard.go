package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

func validateCredentialDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	return validateCredentialDirectoryInfo(dir, info)
}

func ensureCredentialDirectory(dir string) error {
	created := false
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, CredentialDirectoryMode); err != nil {
			return err
		}
		created = true
	} else if err != nil {
		return err
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if created {
		if err := os.Chmod(dir, CredentialDirectoryMode); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
		if err != nil {
			return err
		}
	}
	return validateCredentialDirectoryInfo(dir, info)
}

func validateCredentialDirectoryInfo(dir string, info fs.FileInfo) error {
	mode := info.Mode()
	if mode&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: credential directory is a symlink", ErrInsecureCredentialPermissions)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: credential directory is not a directory", ErrInsecureCredentialPermissions)
	}
	return withChmodHint(ValidateCredentialDirectoryMode(mode), dir, CredentialDirectoryMode)
}

func validateCredentialReplacementTarget(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return validateCredentialFileType(info) // the rename installs a 0600 file
}

func validateCredentialFileInfo(path string, info fs.FileInfo) error {
	if err := validateCredentialFileType(info); err != nil {
		return err
	}
	return withChmodHint(ValidateCredentialFileMode(info.Mode()), path, CredentialFileMode)
}

func writeCredentialFileAtomically(ctx context.Context, path string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	tmpPath := file.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tmpPath)
		}
	}()

	closeFile := func() error {
		if file == nil {
			return nil
		}
		err := file.Close()
		file = nil
		return err
	}

	if err := file.Chmod(mode); err != nil {
		_ = closeFile()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = closeFile()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = closeFile()
		return err
	}
	if err := closeFile(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateCredentialTempFile(tmpPath, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	removeTemp = false
	if err := syncCredentialDirectory(dir); err != nil {
		return err
	}
	return nil
}

func validateCredentialTempFile(path string, mode fs.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err := validateCredentialFileInfo(path, info); err != nil {
		return err
	}
	if info.Mode().Perm() != mode {
		return fmt.Errorf("%w: credential temp file mode %s", ErrInsecureCredentialPermissions, info.Mode().Perm())
	}
	return nil
}

func syncCredentialDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}
	return nil
}
