package privatefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrTooLarge reports a file larger than the caller's read limit.
var ErrTooLarge = errors.New("private file is too large")

// WriteAtomic replaces path with data in mode. It writes and syncs a temp file
// in the same directory, re-checks the temp file against the policy (mode
// must equal mode exactly), renames it over path and syncs the directory. On
// failure before the rename the temp file is removed and path is unchanged.
// Callers check the directory (EnsureDir) and the target (CheckReplaceTarget)
// first.
func (p Policy) WriteAtomic(ctx context.Context, path string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.CheckFileMode(mode); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmpPath, err := writeTemp(p, dir, "."+filepath.Base(path)+".tmp-", data, mode)
	if err != nil {
		return err
	}
	if err := p.installTemp(ctx, tmpPath, path, mode); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return SyncDir(dir)
}

// ReadFileNoFollow opens path without following a symlink and reads it after
// checking the opened file against the policy, so the file judged is the file
// read. It reads at most limit bytes and fails with ErrTooLarge beyond that.
func (p Policy) ReadFileNoFollow(path string, limit int64) ([]byte, error) {
	file, err := OpenReadNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return p.ReadOpenFile(path, file, limit)
}

// ReadOpenFile checks file, opened from path without following a symlink,
// against the policy and reads at most limit bytes from it. It fails with
// ErrTooLarge when the file holds more.
func (p Policy) ReadOpenFile(path string, file *os.File, limit int64) ([]byte, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if err := p.CheckFileInfo(path, info); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit)
	}
	return data, nil
}

// SyncDir flushes a directory entry change (create, rename, remove) to disk.
// A filesystem that cannot sync directories (os.ErrInvalid) is not an error.
func SyncDir(dir string) error {
	file, err := openSyncDir(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}
	return nil
}

func (p Policy) installTemp(ctx context.Context, tmpPath, path string, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.checkTemp(tmpPath, mode); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func (p Policy) checkTemp(tmpPath string, mode fs.FileMode) error {
	info, err := os.Lstat(tmpPath)
	if err != nil {
		return err
	}
	return checkTempInfo(p, tmpPath, info, mode)
}

func checkTempInfo(p Policy, tmpPath string, info fs.FileInfo, mode fs.FileMode) error {
	if err := p.CheckFileInfo(tmpPath, info); err != nil {
		return err
	}
	if info.Mode().Perm() != mode {
		return p.violation("%s temp file mode %s", p.Label, info.Mode().Perm())
	}
	return nil
}

// writeTemp creates a temp file in dir from pattern, sets mode, verifies the
// opened temp file against p, writes data and syncs it. It returns the temp
// path, or removes the file on failure.
func writeTemp(p Policy, dir, pattern string, data []byte, mode fs.FileMode) (string, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	err = errors.Join(fillTemp(p, file, data, mode), file.Close())
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func fillTemp(p Policy, file *os.File, data []byte, mode fs.FileMode) error {
	if err := file.Chmod(mode); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err := checkTempInfo(p, file.Name(), info, mode); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}
