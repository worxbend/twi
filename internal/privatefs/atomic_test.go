//go:build unix

package privatefs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

func TestWriteAtomicReplacesWithPrivateModeAndNoTemp(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	path := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { // a too-open file is replaced, not refused
		t.Fatal(err)
	}

	if err := privatefs.CredentialPolicy().WriteAtomic(context.Background(), path, []byte("new"), 0o600); err != nil {
		t.Fatalf("WriteAtomic = %v, want nil", err)
	}
	assertContent(t, path, "new")
	assertPerm(t, path, 0o600)
	assertOnlyEntry(t, dir, "credentials.json")
}

func TestWriteAtomicCanceledContextWritesNothing(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	path := filepath.Join(dir, "credentials.json")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := privatefs.CredentialPolicy().WriteAtomic(ctx, path, []byte("new"), 0o600); !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteAtomic(canceled) = %v, want context.Canceled", err)
	}
	assertNoEntries(t, dir)
}

// The temp file is re-checked against the policy before the rename, so a mode
// the policy forbids never reaches the target path.
func TestWriteAtomicRevalidatesTheTempFile(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	path := filepath.Join(dir, "credentials.json")

	err := privatefs.CredentialPolicy().WriteAtomic(context.Background(), path, []byte("new"), 0o640)
	if !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("WriteAtomic(0640) = %v, want ErrInsecure", err)
	}
	assertNoEntries(t, dir)

	missingPath := filepath.Join(dir, "missing", "credentials.json")
	if err := privatefs.CredentialPolicy().WriteAtomic(context.Background(), missingPath, []byte("new"), 0o640); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("WriteAtomic(missing dir, 0640) = %v, want ErrInsecure before temp creation", err)
	}
}

func TestReadFileNoFollow(t *testing.T) {
	t.Parallel()
	policy := privatefs.CredentialPolicy()
	path := fileWithMode(0o600)(t, resolvedTempDir(t))
	data, err := policy.ReadFileNoFollow(path, 64)
	if err != nil || string(data) != "private" {
		t.Fatalf("ReadFileNoFollow = %q, %v, want %q", data, err, "private")
	}
	if _, err := policy.ReadFileNoFollow(path, int64(len("private"))-1); !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("ReadFileNoFollow(over limit) = %v, want ErrTooLarge", err)
	}
	if _, err := policy.ReadFileNoFollow(fileWithMode(0o644)(t, resolvedTempDir(t)), 64); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("ReadFileNoFollow(0644) = %v, want ErrInsecure", err)
	}
	if _, err := policy.ReadFileNoFollow(symlinkToPrivateFile(t, resolvedTempDir(t)), 64); err == nil {
		t.Fatal("ReadFileNoFollow(symlink) read through the link")
	}
}

func TestReadFileNoFollowRejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	if _, err := privatefs.CredentialPolicy().ReadFileNoFollow(fifo, 64); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("ReadFileNoFollow(fifo) = %v, want ErrInsecure", err)
	}
}

func TestSyncDir(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	if err := privatefs.SyncDir(dir); err != nil {
		t.Fatalf("SyncDir = %v, want nil", err)
	}
	if err := privatefs.SyncDir(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SyncDir(missing) = %v, want os.ErrNotExist", err)
	}
	link := symlinkToPrivateDir(t, resolvedTempDir(t))
	if err := privatefs.SyncDir(link); err == nil || (!errors.Is(err, syscall.ELOOP) && !errors.Is(err, syscall.EMLINK) && !errors.Is(err, syscall.ENOTDIR)) {
		t.Fatalf("SyncDir(symlink) = %v, want ELOOP/EMLINK/ENOTDIR", err)
	}
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	if err := privatefs.SyncDir(fifo); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("SyncDir(fifo) = %v, want ENOTDIR", err)
	}
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v, want %q", path, got, err, want)
	}
}

func assertOnlyEntry(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("%s holds %v, want only %s", dir, entryNames(entries), name)
	}
}

func assertNoEntries(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s holds %v, want nothing", dir, entryNames(entries))
	}
}

func entryNames(entries []os.DirEntry) string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return strings.Join(names, ", ")
}
