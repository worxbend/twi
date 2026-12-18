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

	// Verify openCredentialFileNoFollow opens with O_NONBLOCK so even a TOCTOU
	// swap after Lstat fails fast in ReadOpenFile instead of hanging.
	file, err := openCredentialFileNoFollow(fifo)
	if err != nil {
		t.Fatalf("openCredentialFileNoFollow(fifo) = %v, want non-blocking open", err)
	}
	defer file.Close()
	if _, err := credentialPolicy().ReadOpenFile(fifo, file, maxCredentialFileBytes); !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("ReadOpenFile(fifo) = %v, want ErrInsecureCredentialPermissions", err)
	}

	store := newCredentialFileStoreForTest(t, fifo)
	if _, _, err := store.LoadCredentials(context.Background()); !errors.Is(err, ErrInsecureCredentialPermissions) {
		t.Fatalf("LoadCredentials(fifo) = %v, want ErrInsecureCredentialPermissions", err)
	}
}
