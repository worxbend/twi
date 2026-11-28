//go:build unix

package privatefs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
)

func TestWithLockCreatesPrivateLockAndReturnsActionError(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	actionErr := errors.New("action failed")

	err := privatefs.WithLock(context.Background(), dir, "account.lock", func() error { return actionErr })
	if !errors.Is(err, actionErr) {
		t.Fatalf("WithLock = %v, want the action error", err)
	}
	assertPerm(t, filepath.Join(dir, "account.lock"), 0o600)
}

func TestWithLockExcludesASecondHolderUntilRelease(t *testing.T) {
	t.Parallel()
	dir := resolvedTempDir(t)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- privatefs.WithLock(context.Background(), dir, "account.lock", func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	ran := false
	err := privatefs.WithLock(ctx, dir, "account.lock", func() error { ran = true; return nil })
	if !errors.Is(err, context.DeadlineExceeded) || ran {
		t.Fatalf("second WithLock while held = %v (ran %v), want DeadlineExceeded without running", err, ran)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first WithLock = %v, want nil", err)
	}
	if err := privatefs.WithLock(context.Background(), dir, "account.lock", func() error { ran = true; return nil }); err != nil || !ran {
		t.Fatalf("WithLock after release = %v (ran %v), want the action to run", err, ran)
	}
}

func TestWithLockRejectsUnsafeLockFiles(t *testing.T) {
	t.Parallel()
	never := func() error { t.Error("action ran on an unsafe lock file"); return nil }

	open := fileWithMode(0o644)(t, resolvedTempDir(t))
	err := privatefs.WithLock(context.Background(), filepath.Dir(open), filepath.Base(open), never)
	if !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("WithLock(0644 lock) = %v, want ErrInsecure", err)
	}

	link := symlinkToPrivateFile(t, resolvedTempDir(t))
	if err := privatefs.WithLock(context.Background(), filepath.Dir(link), filepath.Base(link), never); err == nil {
		t.Fatal("WithLock followed a symlinked lock file")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("symlinked lock file disappeared: %v", err)
	}
}
