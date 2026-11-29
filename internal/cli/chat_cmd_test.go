package cli

import (
	"strings"
	"testing"
)

func TestMockChat(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	run := runCLI(t, r, "chat", "--mock", "--channel", "example")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "#example") {
		t.Fatalf("mock chat output missing channel: %q", run.stdout)
	}
}

func TestMockChatIgnoresMalformedStoredCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	writeRawStoredCredentialFile(t, r, `{"version":1,"twitch":{"access_token":"oauth:stored-secret","expires_at":"oauth:bad-time"}}`)

	run := runCLI(t, r, "chat", "--mock", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "#example") {
		t.Fatalf("mock chat output missing channel: %q", run.stdout)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:stored-secret", "stored-secret", "oauth:bad-time", "bad-time")
}

// `twi chat` with no configured channel now launches into the empty state
// instead of exiting; only missing credentials still stop it.
func TestChatWithoutChannelsDoesNotExitEarly(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	run := runCLI(t, r, "chat", "--mock", "--config", t.TempDir()+"/missing.toml")
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if strings.Contains(run.stderr, "no channel configured") {
		t.Fatalf("stderr still reports the removed no-channel guard: %q", run.stderr)
	}
}
