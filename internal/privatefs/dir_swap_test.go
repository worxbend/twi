//go:build unix

package privatefs_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
)

// swappedDir opens a private directory with policy, then moves it to
// judged and puts a new private directory at its old path, as an attacker
// who can write the parent would between a check and a use (ADR 0013).
func swappedDir(t *testing.T) (held *privatefs.Dir, path, judged string) {
	t.Helper()
	base := t.TempDir()
	path = filepath.Join(base, "creds")
	if err := privatefs.CredentialPolicy().EnsureDir(path); err != nil {
		t.Fatal(err)
	}
	held, err := privatefs.OpenDir(privatefs.CredentialPolicy(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	judged = filepath.Join(base, "judged")
	if err := os.Rename(path, judged); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return held, path, judged
}

// TestDirWriteStaysInJudgedDirectory: after the swap a path-based write
// lands in the replacement, while the Dir writes into the inode it checked.
func TestDirWriteStaysInJudgedDirectory(t *testing.T) {
	t.Parallel()
	held, path, judged := swappedDir(t)
	if err := privatefs.CredentialPolicy().WriteAtomic(context.Background(), filepath.Join(path, "by-path.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := held.WriteAtomic(context.Background(), "token.json", []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "by-path.json")); err != nil {
		t.Fatalf("path-based write did not follow the swap (the race this guards against): %v", err)
	}
	data, err := os.ReadFile(filepath.Join(judged, "token.json"))
	if err != nil || string(data) != `{"a":1}` {
		t.Fatalf("judged directory holds %q, %v; want the anchored write", data, err)
	}
	if _, err := os.Lstat(filepath.Join(path, "token.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("anchored write reached the swapped directory: %v", err)
	}
	assertPerm(t, filepath.Join(judged, "token.json"), 0o600)
	assertOnlyEntries(t, judged, "token.json")
}

// TestDirReadAndRemoveStayInJudgedDirectory: reads and removals through the
// Dir act on the checked inode, never on the replacement.
func TestDirReadAndRemoveStayInJudgedDirectory(t *testing.T) {
	t.Parallel()
	held, path, judged := swappedDir(t)
	for dir, content := range map[string]string{judged: "judged", path: "swapped"} {
		if err := os.WriteFile(filepath.Join(dir, "token.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := held.ReadFile("token.json", 64); err != nil || string(data) != "judged" {
		t.Fatalf("ReadFile = %q, %v; want the judged file", data, err)
	}
	if err := held.Remove("token.json"); err != nil {
		t.Fatal(err)
	}
	if err := held.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(judged, "token.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Remove left the judged file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(path, "token.json")); err != nil {
		t.Fatalf("Remove reached the swapped directory: %v", err)
	}
}

// TestDirLockAndLockHeld: a lock taken through the Dir is held; an unlocked
// or missing lock file is not.
func TestDirLockAndLockHeld(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	held, err := privatefs.OpenDir(privatefs.StatePolicy(), resolvedDir(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	lock, err := held.Lock(context.Background(), "state.lock")
	if err != nil {
		t.Fatal(err)
	}
	if locked, err := held.LockHeld("state.lock"); err != nil || !locked {
		t.Fatalf("LockHeld while locked = %v, %v; want true (flock is per open file)", locked, err)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.lock", "missing.lock"} {
		if locked, err := held.LockHeld(name); err != nil || locked {
			t.Fatalf("LockHeld(%s) unlocked = %v, %v; want false, nil", name, locked, err)
		}
	}
}

// TestDirLockStaysInJudgedDirectory: after the swap Lock and LockHeld still
// work on the lock files of the directory checked. A holder of the
// replacement's lock neither blocks the Dir nor counts as its holder, a
// missing lock file is created in the judged directory only, and a live lock
// missing from the replacement is still held.
func TestDirLockStaysInJudgedDirectory(t *testing.T) {
	t.Parallel()
	swapped, path, judged := swappedDir(t)
	for _, dir := range []string{path, judged} {
		if err := os.WriteFile(filepath.Join(dir, "state.lock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other := lockPath(t, filepath.Join(path, "state.lock"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := swapped.Lock(ctx, "state.lock")
	if err != nil {
		t.Fatalf("Lock after the swap = %v; want the judged file's lock, not a wait on the replacement's", err)
	}
	if locked, err := privatefs.LockHeld(filepath.Join(judged, "state.lock")); err != nil || !locked {
		t.Fatalf("judged state.lock held = %v, %v; want the Dir's lock on it", locked, err)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if locked, err := swapped.LockHeld("state.lock"); err != nil || locked {
		t.Fatalf("LockHeld after the swap = %v, %v; the replacement's holder guards nothing in the judged directory", locked, err)
	}
	if err := other.Unlock(); err != nil {
		t.Fatal(err)
	}

	fresh, err := swapped.Lock(ctx, "fresh.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Unlock()
	assertPerm(t, filepath.Join(judged, "fresh.lock"), 0o600)
	if _, err := os.Lstat(filepath.Join(path, "fresh.lock")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Lock created its file in the swapped directory: %v", err)
	}
	live := lockPath(t, filepath.Join(judged, "lease.lock"))
	defer live.Unlock()
	if locked, err := swapped.LockHeld("lease.lock"); err != nil || !locked {
		t.Fatalf("LockHeld(live lease missing from the swapped path) = %v, %v; want true", locked, err)
	}
}

// TestDirLockRefusesInRootSymlink: os.Root follows a symlink that stays in
// the directory, so the lock file must be judged as Open judges a file; a
// dangling one is not created through.
func TestDirLockRefusesInRootSymlink(t *testing.T) {
	t.Parallel()
	dir := resolvedDir(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "real.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"link.lock": "real.lock", "dangling.lock": "target.lock"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	held, err := privatefs.OpenDir(privatefs.StatePolicy(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for _, name := range []string{"link.lock", "dangling.lock"} {
		if lock, err := held.Lock(context.Background(), name); !errors.Is(err, privatefs.ErrInsecure) {
			_ = lock.Unlock()
			t.Errorf("Lock(%s) = %v, want ErrInsecure", name, err)
		}
		if _, err := held.LockHeld(name); !errors.Is(err, privatefs.ErrInsecure) {
			t.Errorf("LockHeld(%s) = %v, want ErrInsecure", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "target.lock")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Lock created a dangling symlink's target: %v", err)
	}
}

// lockPath takes the lock on path by path, as another process would.
func lockPath(t *testing.T, path string) *privatefs.FileLock {
	t.Helper()
	lock, err := privatefs.Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return lock
}

func TestDirReadRejectsInRootSymlink(t *testing.T) {
	t.Parallel()
	dir := resolvedDir(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "real"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := privatefs.OpenDir(privatefs.CredentialPolicy(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	for _, name := range []string{"link", "fifo"} {
		if _, err := held.ReadFile(name, 10); !errors.Is(err, privatefs.ErrInsecure) {
			t.Errorf("ReadFile(%s) = %v, want ErrInsecure", name, err)
		}
		if err := held.Remove(name); !errors.Is(err, privatefs.ErrInsecure) {
			t.Errorf("Remove(%s) = %v, want ErrInsecure", name, err)
		}
	}
	if err := held.WriteAtomic(context.Background(), "link", []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "real")); err != nil || string(data) != "x" {
		t.Fatalf("WriteAtomic over a symlink wrote through it: %q, %v", data, err)
	}
	assertPerm(t, filepath.Join(dir, "link"), 0o600)
	if _, err := held.ReadFile("real", 0); !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("ReadFile past its limit = %v, want ErrTooLarge", err)
	}
}

func TestOpenDirAppliesTheDirectoryRules(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for name, build := range map[string]func(*testing.T, string) string{
		"symlink":   symlinkToPrivateDir,
		"too open":  dirWithMode(0o750),
		"not a dir": fileWithMode(0o600),
	} {
		path := build(t, dirNamed(t, root, name))
		if held, err := privatefs.OpenDir(privatefs.CredentialPolicy(), path); !errors.Is(err, privatefs.ErrInsecure) {
			if held != nil {
				_ = held.Close()
			}
			t.Errorf("OpenDir(%s) = %v, want ErrInsecure", name, err)
		}
	}
	if _, err := privatefs.OpenDir(privatefs.CredentialPolicy(), filepath.Join(root, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("OpenDir(missing) = %v, want fs.ErrNotExist", err)
	}
}

func TestDirWriteAtomicCanceledOrBadModeWritesNothing(t *testing.T) {
	t.Parallel()
	dir := resolvedDir(t, t.TempDir())
	held, err := privatefs.OpenDir(privatefs.CredentialPolicy(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := held.WriteAtomic(ctx, "token.json", []byte("x"), 0o600); !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteAtomic(canceled) = %v, want context.Canceled", err)
	}
	if err := held.WriteAtomic(context.Background(), "token.json", []byte("x"), 0o644); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("WriteAtomic(0644) = %v, want ErrInsecure", err)
	}
	assertOnlyEntries(t, dir)
}

// resolvedDir makes dir private with its symlinks resolved, for the policies
// that judge ancestors.
func resolvedDir(t *testing.T, dir string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func assertOnlyEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s holds %v, want %v", dir, got, want)
	}
}
