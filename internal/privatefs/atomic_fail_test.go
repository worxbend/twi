//go:build unix

package privatefs_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

// atomicWriter is Policy.WriteAtomic or Dir.WriteAtomic, writing name in dir.
type atomicWriter func(t *testing.T, dir, name string) error

func policyWriter(t *testing.T, dir, name string) error {
	t.Helper()
	return privatefs.CredentialPolicy().WriteAtomic(context.Background(), filepath.Join(dir, name), []byte("new"), 0o600)
}

func heldDirWriter(t *testing.T, dir, name string) error {
	t.Helper()
	held, err := privatefs.OpenDir(privatefs.CredentialPolicy(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	return held.WriteAtomic(context.Background(), name, []byte("new"), 0o600)
}

// TestWriteAtomicFailuresLeaveTheTargetAndNoTemp injects the failures an
// atomic write can meet without a seam: the temp file cannot be created in a
// read-only directory, and the rename fails over a directory. Each write
// fails, leaves the target as it was, and removes its temp file.
func TestWriteAtomicFailuresLeaveTheTargetAndNoTemp(t *testing.T) {
	t.Parallel()
	writers := map[string]atomicWriter{"Policy": policyWriter, "Dir": heldDirWriter}
	for name, write := range writers {
		t.Run(name+" in a read-only directory", func(t *testing.T) {
			t.Parallel()
			if os.Geteuid() == 0 {
				t.Skip("root ignores the read-only directory mode")
			}
			dir := resolvedDir(t, t.TempDir())
			if err := os.WriteFile(filepath.Join(dir, "token.json"), []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			if err := write(t, dir, "token.json"); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("WriteAtomic = %v, want fs.ErrPermission", err)
			}
			assertContent(t, filepath.Join(dir, "token.json"), "old")
			assertOnlyEntries(t, dir, "token.json")
		})
		t.Run(name+" over a directory", func(t *testing.T) {
			t.Parallel()
			dir := resolvedDir(t, t.TempDir())
			target := filepath.Join(dir, "token.json")
			if err := os.Mkdir(target, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "kept"), []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := write(t, dir, "token.json"); err == nil {
				t.Fatal("WriteAtomic over a directory = nil, want the rename error")
			}
			assertOnlyEntries(t, dir, "token.json")
			assertContent(t, filepath.Join(target, "kept"), "old")
		})
	}
	t.Run("Policy in a missing directory", func(t *testing.T) {
		t.Parallel()
		dir := resolvedDir(t, t.TempDir())
		if err := policyWriter(t, filepath.Join(dir, "missing"), "token.json"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("WriteAtomic = %v, want fs.ErrNotExist", err)
		}
		assertOnlyEntries(t, dir)
	})
}
