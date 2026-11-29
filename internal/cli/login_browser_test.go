package cli

import (
	"context"
	"strings"
	"testing"
)

func TestOpenBrowserReportsImmediateExitFailure(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	script := writeBrowserScript(t, t.TempDir(), "#!/bin/sh\nexit 1\n")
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

	script := writeBrowserScript(t, t.TempDir(), "#!/bin/sh\nexit 0\n")
	setEnv(r, "BROWSER="+script)

	if err := r.openBrowser(context.Background(), "https://example.test/auth"); err != nil {
		t.Fatalf("openBrowser returned error: %v", err)
	}
}
