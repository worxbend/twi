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

// TestDirLockRefusesAFileOutsideTheJudgedDirectory: a lock taken by path
// after the swap would guard nothing in the judged directory, so Lock and
// LockHeld refuse it; before the swap both work.
func TestDirLockRefusesAFileOutsideTheJudgedDirectory(t *testing.T) {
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

	swapped, path, judged := swappedDir(t)
	for _, dir := range []string{path, judged} {
		if err := os.WriteFile(filepath.Join(dir, "state.lock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if lock, err := swapped.Lock(context.Background(), "state.lock"); !errors.Is(err, privatefs.ErrInsecure) {
		_ = lock.Unlock()
		t.Fatalf("Lock after the swap = %v, want ErrInsecure", err)
	}
	if _, err := swapped.LockHeld("state.lock"); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("LockHeld after the swap = %v, want ErrInsecure", err)
	}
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
