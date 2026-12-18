//go:build unix

package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCredentialFileStoreRejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "twi")
	if err := os.MkdirAll(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("mkdir credential dir: %v", err)
	}
	if err := os.Chmod(dir, credentialPolicy().MaxDirMode); err != nil {
		t.Fatalf("chmod credential dir: %v", err)
	}
	fifo := filepath.Join(dir, "credentials.json")
	if err := syscall.Mkfifo(fifo, uint32(CredentialFileMode)); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	// privatefs.Dir judges the entry by Lstat before it opens it, and opens
	// with O_NONBLOCK, so even a swap after the Lstat fails fast instead of
	// hanging.
	store := newCredentialFileStoreForTest(t, fifo)
	if _, _, err := store.LoadCredentials(context.Background()); !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("LoadCredentials(fifo) = %v, want ErrInsecureCredentialPermissions", err)
	}
}
