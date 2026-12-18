package privatefs

import (
	"context"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
)

// Dir is a private directory, checked and then held open. Files read,
// written, removed and locked through it stay in the directory that was
// judged, even when an entry above it is swapped after the check (ADR 0013).
//
// os.Root anchors the operations to the open directory, but it follows a
// symlink that stays inside it, even with O_NOFOLLOW. So every file Dir opens
// is judged by Lstat first, and the file opened must be that inode.
type Dir struct {
	policy Policy
	path   string
	root   *os.Root
}

// OpenDir checks path with p.CheckDir, opens it, and verifies that the
// directory opened is the one judged: the same inode, with p's owner and mode
// rules applied to it. Non-unix builds fail closed.
func OpenDir(p Policy, path string) (*Dir, error) {
	if err := p.CheckDir(path); err != nil {
		return nil, err
	}
	judged, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	root, err := openRoot(path)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err == nil && !os.SameFile(judged, opened) {
		err = p.violation("%s directory changed while it was opened", p.Label)
	}
	if err == nil {
		err = p.CheckDirInfo(path, opened)
	}
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &Dir{policy: p, path: path, root: root}, nil
}

// Close releases the directory.
func (d *Dir) Close() error { return d.root.Close() }

// Open opens name, a regular file in d, for reading. It never blocks on a
// FIFO. The caller applies the owner and mode rules to the opened file, as
// ReadOpenFile does.
func (d *Dir) Open(name string) (*os.File, error) {
	judged, err := d.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if err := d.policy.CheckFileType(judged); err != nil {
		return nil, err
	}
	file, err := d.root.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, err
	}
	if err := d.same(judged, file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// ReadFile reads name, a regular file in d, after every file rule of the
// policy, at most limit bytes; beyond that it fails with ErrTooLarge.
func (d *Dir) ReadFile(name string, limit int64) ([]byte, error) {
	file, err := d.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return d.policy.ReadOpenFile(d.join(name), file, limit)
}

// ReadDir lists d's entries in directory order. Each entry's Info describes
// the entry in d.
func (d *Dir) ReadDir() ([]fs.DirEntry, error) {
	file, err := d.root.Open(".")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.ReadDir(-1)
}

// WriteAtomic replaces name in d with data in mode, as Policy.WriteAtomic
// does: a temp file created exclusively in d (which never follows a symlink),
// checked, synced and renamed over name in d, then d synced. On failure
// before the rename the temp file is removed and name is unchanged.
func (d *Dir) WriteAtomic(ctx context.Context, name string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.policy.CheckFileMode(mode); err != nil {
		return err
	}
	tmp, err := d.writeTemp("."+name+".tmp-", data, mode)
	if err != nil {
		return err
	}
	if err := d.installTemp(ctx, tmp, name, mode); err != nil {
		_ = d.root.Remove(tmp)
		return err
	}
	return d.Sync()
}

// Remove removes name from d. A symlink or other non-regular entry is
// refused (CheckFileType), so is not removed.
func (d *Dir) Remove(name string) error {
	info, err := d.root.Lstat(name)
	if err != nil {
		return err
	}
	if err := d.policy.CheckFileType(info); err != nil {
		return err
	}
	return d.root.Remove(name)
}

// Sync flushes a change to d's entries to disk, as SyncDir does.
func (d *Dir) Sync() error {
	file, err := d.root.Open(".")
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}
	return nil
}

// Lock takes the lock on name, a lock file in d, as Lock does. The file
// locked must be the entry in d, so a swapped directory cannot move a lock
// away from the files it guards.
func (d *Dir) Lock(ctx context.Context, name string) (*FileLock, error) {
	lock, err := Lock(ctx, d.join(name))
	if err != nil {
		return nil, err
	}
	if err := d.holds(name, lock.file); err != nil {
		return nil, errors.Join(err, lock.Unlock())
	}
	return lock, nil
}

func (d *Dir) join(name string) string { return filepath.Join(d.path, name) }

// holds checks that file, opened from d's path, is the entry name in d. An
// entry removed since the open reports fs.ErrNotExist.
func (d *Dir) holds(name string, file *os.File) error {
	entry, err := d.root.Lstat(name)
	if err != nil {
		return err
	}
	return d.same(entry, file)
}

func (d *Dir) same(judged fs.FileInfo, file *os.File) error {
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(judged, opened) {
		return d.policy.violation("%s file changed while it was opened", d.policy.Label)
	}
	return nil
}

// writeTemp creates a temp file in d from prefix, as os.CreateTemp does, and
// fills it (fillTemp). It returns the temp name, or removes the file on
// failure.
func (d *Dir) writeTemp(prefix string, data []byte, mode fs.FileMode) (string, error) {
	for range 10000 {
		name := prefix + strconv.FormatUint(rand.Uint64(), 36)
		file, err := d.root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := errors.Join(fillTemp(d.policy, file, data, mode), file.Close()); err != nil {
			_ = d.root.Remove(name)
			return "", err
		}
		return name, nil
	}
	return "", &fs.PathError{Op: "createtemp", Path: d.join(prefix + "*"), Err: fs.ErrExist}
}

func (d *Dir) installTemp(ctx context.Context, tmp, name string, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := d.root.Lstat(tmp)
	if err != nil {
		return err
	}
	if err := checkTempInfo(d.policy, d.join(tmp), info, mode); err != nil {
		return err
	}
	return d.root.Rename(tmp, name)
}
