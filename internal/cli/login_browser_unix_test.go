//go:build unix

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startLongLivedBrowser points BROWSER at a script that records its PID and
// keeps running like a real browser, opens it through openBrowser, and
// returns the PID. The process is killed when the test ends.
func startLongLivedBrowser(t *testing.T, ctx context.Context) int {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "browser.pid")
	script := filepath.Join(dir, "browser")
	body := "#!/bin/sh\necho $$ > '" + pidFile + ".tmp'\nmv '" + pidFile + ".tmp' '" + pidFile + "'\nexec sleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t, "BROWSER="+script)
	r.browserExitGracePeriod = 50 * time.Millisecond
	if err := r.openBrowser(ctx, "https://example.test/auth"); err != nil {
		t.Fatalf("openBrowser returned error: %v", err)
	}
	pid := readBrowserPID(t, pidFile)
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

func readBrowserPID(t *testing.T, pidFile string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(pidFile)
		if err == nil {
			pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				t.Fatalf("browser pid file %q: %v", raw, err)
			}
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("browser script never wrote its pid")
	return 0
}

func TestOpenBrowserLeavesBrowserRunningAfterLoginContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pid := startLongLivedBrowser(t, ctx)

	cancel()

	// A context-bound command is killed asynchronously after cancel, so
	// watch the process for a while instead of checking once.
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			t.Fatalf("browser process %d is gone after the login context ended: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOpenBrowserStartsBrowserInItsOwnSession(t *testing.T) {
	t.Parallel()
	pid := startLongLivedBrowser(t, context.Background())

	sid, err := unix.Getsid(pid)
	if err != nil {
		t.Fatalf("Getsid(%d): %v", pid, err)
	}
	if sid != pid {
		t.Fatalf("browser session = %d, want its own session %d so terminal signals to twi do not reach it", sid, pid)
	}
}
