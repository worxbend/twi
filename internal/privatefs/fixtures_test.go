//go:build unix

package privatefs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// resolvedTempDir returns a temp dir with its symlinks resolved, so the
// ancestor walk of HistoryPolicy does not trip on a platform temp root such as
// macOS /var -> /private/var.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	return dir
}

// fileWithMode returns a fixture maker for a regular file with mode. It skips
// the test when the platform silently drops a requested special bit.
func fileWithMode(mode fs.FileMode) func(t *testing.T, root string) string {
	return func(t *testing.T, root string) string {
		t.Helper()
		path := filepath.Join(root, "file")
		if err := os.WriteFile(path, []byte("private"), 0o600); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
		chmodOrSkip(t, path, mode)
		return path
	}
}

// dirWithMode returns a fixture maker for an empty directory with mode.
func dirWithMode(mode fs.FileMode) func(t *testing.T, root string) string {
	return func(t *testing.T, root string) string {
		t.Helper()
		path := filepath.Join(root, "dir")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatalf("mkdir fixture: %v", err)
		}
		chmodOrSkip(t, path, mode)
		return path
	}
}

func symlinkToPrivateFile(t *testing.T, root string) string {
	t.Helper()
	target := fileWithMode(0o600)(t, root)
	return symlinkTo(t, target, filepath.Join(root, "file-link"))
}

func symlinkToPrivateDir(t *testing.T, root string) string {
	t.Helper()
	target := dirWithMode(0o700)(t, root)
	return symlinkTo(t, target, filepath.Join(root, "dir-link"))
}

// privateDirUnderSymlinkedAncestor builds root/link -> root/real and returns
// root/link/leaf, a private directory reached through a symlinked ancestor.
func privateDirUnderSymlinkedAncestor(t *testing.T, root string) string {
	t.Helper()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "leaf"), 0o700); err != nil {
		t.Fatalf("mkdir fixture: %v", err)
	}
	return filepath.Join(symlinkTo(t, real, filepath.Join(root, "link")), "leaf")
}

func symlinkTo(t *testing.T, target, link string) string {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink fixture: %v", err)
	}
	return link
}

func chmodOrSkip(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod fixture %#o: %v", mode, err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat fixture: %v", err)
	}
	const special = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
	if info.Mode()&special != mode&special {
		t.Skipf("platform did not keep special bits %s on %s", mode&special, path)
	}
}
