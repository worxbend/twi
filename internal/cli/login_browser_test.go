package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenBrowserReportsImmediateExitFailure(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	script := filepath.Join(t.TempDir(), "browser")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	setEnv(r, "BROWSER="+script)

	err := r.openBrowser(context.Background(), "https://example.test/auth")
	if err == nil {
		t.Fatal("openBrowser returned nil, want an error for a browser command that exits non-zero at once")
	}
	if !strings.Contains(err.Error(), "browser command") {
		t.Fatalf("openBrowser error = %q, want browser command context", err.Error())
	}
}

func TestOpenBrowserSucceedsWhenCommandExitsZero(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	script := filepath.Join(t.TempDir(), "browser")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	setEnv(r, "BROWSER="+script)

	if err := r.openBrowser(context.Background(), "https://example.test/auth"); err != nil {
		t.Fatalf("openBrowser returned error: %v", err)
	}
}
