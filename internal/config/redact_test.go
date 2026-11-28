package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactedStringDoesNotLeakSecrets(t *testing.T) {
	cfg := Default()
	cfg.Path = filepath.Join(t.TempDir(), "config.toml?state=path-state-secret&code=path-code-secret")
	cfg.Twitch.OAuthToken = "oauth:secret"
	cfg.Twitch.RefreshToken = "refresh-secret"
	cfg.Twitch.ClientSecret = "client-secret"

	output := cfg.RedactedString()

	for _, secret := range []string{"oauth:secret", "refresh-secret", "client-secret", "path-state-secret", "path-code-secret"} {
		if strings.Contains(output, secret) {
			t.Fatalf("redacted output leaked %q: %s", secret, output)
		}
	}
	if strings.Count(output, redacted) != 4 {
		t.Fatalf("redacted output = %q, want four redactions", output)
	}
}

func TestRedactedStringIncludesDebugLoggingWithoutLeakingUnsafePath(t *testing.T) {
	cfg := Default()
	cfg.Debug.Enabled = true
	cfg.Debug.LogPath = filepath.Join(t.TempDir(), "debug.log?code=debug-code-secret&client_secret=debug-client-secret")

	output := cfg.RedactedString()

	for _, want := range []string{`debug_logging = true`, `debug_log_path = "[redacted]"`} {
		if !strings.Contains(output, want) {
			t.Fatalf("redacted output missing %q:\n%s", want, output)
		}
	}
	for _, secret := range []string{"debug-code-secret", "debug-client-secret"} {
		if strings.Contains(output, secret) {
			t.Fatalf("redacted output leaked %q:\n%s", secret, output)
		}
	}
}

func TestRedactedStringRedirectURLNotTreatedAsSecret(t *testing.T) {
	cfg := Default()
	cfg.Twitch.RedirectURL = "http://127.0.0.1:9999/custom/callback"
	if got := cfg.RedactedString(); !strings.Contains(got, `twitch_redirect_url = "http://127.0.0.1:9999/custom/callback"`) {
		t.Fatalf("RedactedString() = %q, want plain redirect URL", got)
	}
}
