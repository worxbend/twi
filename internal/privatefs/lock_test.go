//go:build unix

package privatefs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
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

func TestTryLockFailsWithErrLockedWhileHeld(t *testing.T) {
	t.Parallel()
	path := filepath.Join(resolvedTempDir(t), "writer.lock")
	held, err := privatefs.TryLock(path)
	if err != nil {
		t.Fatalf("TryLock = %v, want nil", err)
	}
	assertPerm(t, path, 0o600)

	if second, err := privatefs.TryLock(path); !errors.Is(err, privatefs.ErrLocked) {
		if second != nil {
			_ = second.Unlock()
		}
		t.Fatalf("second TryLock while held = %v, want ErrLocked", err)
	}
	if err := held.Unlock(); err != nil {
		t.Fatalf("Unlock = %v, want nil", err)
	}
	again, err := privatefs.TryLock(path)
	if err != nil {
		t.Fatalf("TryLock after Unlock = %v, want nil", err)
	}
	_ = again.Unlock()
}

func TestLockHeldReportsAnotherHolder(t *testing.T) {
	t.Parallel()
	path := filepath.Join(resolvedTempDir(t), "lease.lock")
	if held, err := privatefs.LockHeld(path); held || err != nil {
		t.Fatalf("LockHeld(missing) = %v, %v; want false, nil", held, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LockHeld created the lock file: %v", err)
	}

	lock, err := privatefs.Lock(context.Background(), path)
	if err != nil {
		t.Fatalf("Lock = %v, want nil", err)
	}
	if held, err := privatefs.LockHeld(path); !held || err != nil {
		t.Fatalf("LockHeld while held = %v, %v; want true, nil", held, err)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatalf("Unlock = %v, want nil", err)
	}
	if held, err := privatefs.LockHeld(path); held || err != nil {
		t.Fatalf("LockHeld after Unlock = %v, %v; want false, nil", held, err)
	}
}

func TestLockHeldRejectsUnsafeLockFiles(t *testing.T) {
	t.Parallel()
	open := fileWithMode(0o644)(t, resolvedTempDir(t))
	if _, err := privatefs.LockHeld(open); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("LockHeld(0644 lock) = %v, want ErrInsecure", err)
	}
	if _, err := privatefs.TryLock(open); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("TryLock(0644 lock) = %v, want ErrInsecure", err)
	}
}

func TestFileLockUnlockNilZeroAndDouble(t *testing.T) {
	t.Parallel()
	var nilLock *privatefs.FileLock
	if err := nilLock.Unlock(); err != nil {
		t.Fatalf("nil Unlock = %v, want nil", err)
	}
	var zeroLock privatefs.FileLock
	if err := zeroLock.Unlock(); err != nil {
		t.Fatalf("zero Unlock = %v, want nil", err)
	}

	path := filepath.Join(resolvedTempDir(t), "double.lock")
	held, err := privatefs.Lock(context.Background(), path)
	if err != nil {
		t.Fatalf("Lock = %v, want nil", err)
	}
	if err := held.Unlock(); err != nil {
		t.Fatalf("first Unlock = %v, want nil", err)
	}
	if err := held.Unlock(); err != nil {
		t.Fatalf("second Unlock = %v, want nil", err)
	}
}

func TestLockPreCanceledDoesNotCreateFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(resolvedTempDir(t), "canceled.lock")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	lock, err := privatefs.Lock(ctx, path)
	if !errors.Is(err, context.Canceled) || lock != nil {
		t.Fatalf("Lock(canceled) = %v, %v; want nil, context.Canceled", lock, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-canceled Lock created lock file: %v", err)
	}
}

func TestLockRejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(resolvedTempDir(t), "pipe.lock")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}
	if _, err := privatefs.TryLock(fifo); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("TryLock(fifo) = %v, want ErrInsecure", err)
	}
	if _, err := privatefs.LockHeld(fifo); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("LockHeld(fifo) = %v, want ErrInsecure", err)
	}
}
