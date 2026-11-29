//go:build unix

package privatefs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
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
	return filepath.Join(symlinkTo(t, realDirWithLeaf(t, root), filepath.Join(root, "link")), "leaf")
}

// privateDirUnderWritableSymlink builds root/shared (mode 0777) holding
// link -> root/real and returns root/shared/link/leaf: another user could
// swap that symlink.
func privateDirUnderWritableSymlink(t *testing.T, root string) string {
	t.Helper()
	shared := dirWithMode(0o777)(t, root)
	return filepath.Join(symlinkTo(t, realDirWithLeaf(t, root), filepath.Join(shared, "link")), "leaf")
}

// privateDirUnderSymlinkChain builds root/hop -> root/dir/link, where
// root/dir/link is the swappable symlink of privateDirUnderWritableSymlink,
// and returns root/hop/leaf.
func privateDirUnderSymlinkChain(t *testing.T, root string) string {
	t.Helper()
	swappable := filepath.Dir(privateDirUnderWritableSymlink(t, root))
	return filepath.Join(symlinkTo(t, swappable, filepath.Join(root, "hop")), "leaf")
}

// privateDirViaAbsoluteDotDot builds the untrustedEscape fixture plus
// root/home/link -> "root/pub/evil/../x" and returns root/home/link/leaf. The
// kernel resolves pub/evil before the "..", reaching root/attack/x/leaf.
func privateDirViaAbsoluteDotDot(t *testing.T, root string) string {
	t.Helper()
	pub := untrustedEscape(t, root)
	link := filepath.Join(dirNamed(t, root, "home"), "link")
	return filepath.Join(symlinkTo(t, filepath.Join(pub, "evil")+"/../x", link), "leaf")
}

// privateDirViaRelativeDotDot builds the untrustedEscape fixture, a decoy
// root/pub/x, and root/home/link -> "../pub/evil/../x", and returns
// root/home/link/leaf. A lexical walk would judge the decoy.
func privateDirViaRelativeDotDot(t *testing.T, root string) string {
	t.Helper()
	pub := untrustedEscape(t, root)
	dirNamed(t, pub, "x")
	link := filepath.Join(dirNamed(t, root, "home"), "link")
	return filepath.Join(symlinkTo(t, "../pub/evil/../x", link), "leaf")
}

// privateDirViaLeadingDotDot builds root/home/link -> "../real", the shape a
// dotfile manager such as GNU Stow creates, and returns root/home/link/leaf.
func privateDirViaLeadingDotDot(t *testing.T, root string) string {
	t.Helper()
	realDirWithLeaf(t, root)
	link := filepath.Join(dirNamed(t, root, "home"), "link")
	return filepath.Join(symlinkTo(t, "../real", link), "leaf")
}

// untrustedEscape creates root/pub (mode 0777) holding the swappable symlink
// evil -> root/attack/deep, and root/attack/x/leaf. It returns root/pub.
func untrustedEscape(t *testing.T, root string) string {
	t.Helper()
	for _, dir := range []string{filepath.Join(root, "attack", "deep"), filepath.Join(root, "attack", "x", "leaf")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir fixture: %v", err)
		}
	}
	pub := dirNamed(t, root, "pub")
	chmodOrSkip(t, pub, 0o777)
	symlinkTo(t, filepath.Join(root, "attack", "deep"), filepath.Join(pub, "evil"))
	return pub
}

// dirNamed creates the 0700 directory parent/name and returns it.
func dirNamed(t *testing.T, parent, name string) string {
	t.Helper()
	dir := filepath.Join(parent, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir fixture: %v", err)
	}
	return dir
}

// privateDirBelowParentMode returns a fixture maker for root/dir/leaf, where
// root/dir has mode and leaf is a private 0700 directory.
func privateDirBelowParentMode(mode fs.FileMode) func(t *testing.T, root string) string {
	return func(t *testing.T, root string) string {
		t.Helper()
		return dirNamed(t, dirWithMode(mode)(t, root), "leaf")
	}
}

// realDirWithLeaf creates root/real/leaf, both 0700, and returns root/real.
func realDirWithLeaf(t *testing.T, root string) string {
	t.Helper()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "leaf"), 0o700); err != nil {
		t.Fatalf("mkdir fixture: %v", err)
	}
	return real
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

// infoOwnedBy describes a file with mode and owner uid, so a test can judge a
// file another user owns without root to chown a fixture.
type infoOwnedBy struct {
	mode fs.FileMode
	uid  uint32
}

func (i infoOwnedBy) Name() string       { return "fixture" }
func (i infoOwnedBy) Size() int64        { return 0 }
func (i infoOwnedBy) Mode() fs.FileMode  { return i.mode }
func (i infoOwnedBy) ModTime() time.Time { return time.Time{} }
func (i infoOwnedBy) IsDir() bool        { return i.mode.IsDir() }
func (i infoOwnedBy) Sys() any           { return &syscall.Stat_t{Uid: i.uid} }
