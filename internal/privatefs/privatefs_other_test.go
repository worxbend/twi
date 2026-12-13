//go:build !unix

package privatefs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

// Non-unix builds have no no-follow open, owner check or flock, so every
// primitive that needs one fails closed (ADR 0013).
func TestNonUnixPrimitivesFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := privatefs.OpenNoFollow(path, os.O_RDONLY, 0); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("OpenNoFollow = %v, want errors.ErrUnsupported", err)
	}
	if _, err := privatefs.OpenReadNoFollow(path); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("OpenReadNoFollow = %v, want errors.ErrUnsupported", err)
	}
	err := privatefs.WithLock(context.Background(), t.TempDir(), "x.lock", func() error { return nil })
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("WithLock = %v, want errors.ErrUnsupported", err)
	}
	if _, err := privatefs.TryLock(path); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("TryLock = %v, want errors.ErrUnsupported", err)
	}
	if _, err := privatefs.LockHeld(path); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("LockHeld = %v, want errors.ErrUnsupported", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if privatefs.Owned(info) {
		t.Fatal("Owned = true, want false on non-unix builds")
	}
}
