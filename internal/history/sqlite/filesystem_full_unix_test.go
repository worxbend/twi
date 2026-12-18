//go:build unix

package sqlite

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// Run only inside an isolated, size-limited filesystem. Never fill a host path.
// scripts/history-disk-full-smoke.sh supplies a private 8 MiB container tmpfs.
func TestIsolatedFilesystemFull(t *testing.T) {
	base := os.Getenv("TWI_ISOLATED_FULL_FILESYSTEM")
	if base == "" {
		t.Skip("requires isolated limited filesystem")
	}
	if base != "/state" {
		t.Fatal("disk-full fixture must use isolated /state mount")
	}
	path := filepath.Join(base, "private", "history.db")
	s, err := OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	at := time.Now().UTC()
	if err = s.BeginCapture(ctx, "alpha", "full-filesystem", "irc", at); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Append(ctx, message("alpha", "before-full", at)); err != nil {
		t.Fatal(err)
	}
	filler := filepath.Join(base, "filler")
	f, err := os.Create(filler)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(filler)
	chunk := make([]byte, 256*1024)
	var wrote int
	for wrote < 16*1024*1024 {
		n, writeErr := f.Write(chunk)
		wrote += n
		if writeErr != nil {
			err = writeErr
			break
		}
	}
	f.Close()
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("isolated fixture did not produce ENOSPC: bytes=%d error=%v", wrote, err)
	}
	if _, _, err = s.Append(ctx, message("alpha", "during-full", at)); !errors.Is(err, history.ErrStorageFull) {
		t.Fatalf("full filesystem write: %v", err)
	}
	if err = os.Remove(filler); err != nil {
		t.Fatal(err)
	}
	high, err := s.HighWater(ctx)
	if err != nil || high != 1 {
		t.Fatal("exhausted write persisted", high, err)
	}
	if err = s.EndCapture(ctx, "full-filesystem", time.Now().UTC(), false); err != nil {
		t.Fatal(err)
	}
	t.Logf("isolated tmpfs reached ENOSPC after %d filler bytes; capture write stopped, committed history preserved", wrote)
}

func TestCheckFreeDiskOverflowAndBounds(t *testing.T) {
	if err := reserveDisk(filepath.Join(t.TempDir(), "history.db")); err != nil {
		t.Fatalf("reserveDisk on temp dir: %v", err)
	}
	cases := []struct {
		name     string
		err      error
		wantFull bool
	}{
		{"negative bavail", checkFreeDisk(int64(-1), int64(4096)), true},
		{"negative bsize", checkFreeDisk(uint64(1024), int64(-4096)), true},
		{"zero bavail", checkFreeDisk(uint64(0), int64(4096)), true},
		{"zero bsize", checkFreeDisk(uint64(1024), int64(0)), true},
		{"just below 4 MiB", checkFreeDisk(uint64(1023), int64(4096)), true},
		{"exact 4 MiB", checkFreeDisk(uint64(1024), int64(4096)), false},
		{"uint64 wraparound exact 2^64", checkFreeDisk(uint64(1<<52), int64(4096)), false},
		{"uint64 max multiply overflow", checkFreeDisk(uint64(math.MaxUint64), int64(4096)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.wantFull && !errors.Is(tc.err, history.ErrStorageFull) {
				t.Fatalf("got %v, want ErrStorageFull", tc.err)
			}
			if !tc.wantFull && tc.err != nil {
				t.Fatalf("got %v, want nil", tc.err)
			}
		})
	}
}
