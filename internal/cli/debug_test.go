package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatDebugLogFlagWritesRedactedMockLog(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:debug-access-secret")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=debug-refresh-secret")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=debug-client-secret")
	logPath := filepath.Join(t.TempDir(), "debug.log")

	run := runCLI(t, r,
		"chat",
		"--mock",
		"--channel", "example",
		"--debug-log",
		"--debug-log-path", logPath,
	)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile debug log returned error: %v", err)
	}
	output := string(data)
	for _, want := range []string{`"event":"cli.debug_log.opened"`, `"event":"cli.chat.start"`, `"event":"app.start"`, `"mock":true`} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
	assertOutputDoesNotContain(t, output, "oauth:debug-access-secret", "debug-access-secret", "debug-refresh-secret", "debug-client-secret")
}

func TestDebugLogFlagCanDisableEnvLogging(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_DEBUG_LOG=true")
	logPath := filepath.Join(t.TempDir(), "debug.log")

	run := runCLI(t, r,
		"chat",
		"--mock",
		"--channel", "example",
		"--debug-log=false",
		"--debug-log-path", logPath,
	)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("debug log stat error = %v, want not exist", err)
	}
}

func TestDebugLogRejectsExistingGroupReadableFile(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	logPath := filepath.Join(t.TempDir(), "debug.log")
	if err := os.WriteFile(logPath, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := runCLI(t, r,
		"chat",
		"--mock",
		"--channel", "example",
		"--debug-log",
		"--debug-log-path", logPath,
	)

	if run.code != 1 {
		t.Fatalf("Run returned %d, want 1; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "open debug log") || !strings.Contains(run.stderr, "private user-only") {
		t.Fatalf("stderr missing private-permission failure: %q", run.stderr)
	}
}
