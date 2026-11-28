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

// TestRedactDisplayValueCredentialMarkers pins the marker vocabulary config
// display values are scanned with: an explicit "key=" or "key:" pair in the
// underscore or hyphen spelling, plus the oauth:, authorization and bearer
// forms. Bare key names stay readable (SEC-016, T-079).
func TestRedactDisplayValueCredentialMarkers(t *testing.T) {
	markers := []string{
		"oauth:",
		"oauth_token=", "oauth-token=", "oauth_token:", "oauth-token:",
		"access_token=", "access-token=", "access_token:", "access-token:",
		"refresh_token=", "refresh-token=", "refresh_token:", "refresh-token:",
		"client_secret=", "client-secret=", "client_secret:", "client-secret:",
		"authorization_code=", "authorization-code=", "authorization_code:", "authorization-code:",
		"code_verifier=", "code-verifier=", "code_verifier:", "code-verifier:",
		"code_challenge=", "code-challenge=", "code_challenge:", "code-challenge:",
		"state=", "state:", "code=", "code:",
		"authorization=", "authorization: bearer", "bearer ", "bearer%20",
	}
	for _, marker := range markers {
		for _, value := range []string{"x" + marker + "y", strings.ToUpper(marker) + "y"} {
			if got := RedactDisplayValue(value); got != redacted {
				t.Errorf("RedactDisplayValue(%q) = %q, want %q", value, got, redacted)
			}
		}
	}
	for _, value := range []string{
		"authorization", "access_token", "refresh-token", "code_verifier", "client secret",
		"my bearer", "state of the art", "code review", "http://127.0.0.1:9999/callback",
	} {
		if got := RedactDisplayValue(value); got != value {
			t.Errorf("RedactDisplayValue(%q) = %q, want it unchanged", value, got)
		}
	}
}

// TestRedactDisplayValueCredentialShapes is the config row of the SEC-016
// table. The last three rows pin today's over-redaction: a "code:" or
// "code=" marker anywhere hides the whole value. T-183 keeps a key glued to a
// word ("authcode: x") a credential, so these stay redacted on purpose.
func TestRedactDisplayValueCredentialShapes(t *testing.T) {
	for _, value := range []string{
		"access_token=s3cr3t", `oauth:"s3cr3t"`,
		"unicode: y", "status code: 500", "statuscode=500",
	} {
		if got := RedactDisplayValue(value); got != redacted {
			t.Errorf("RedactDisplayValue(%q) = %q, want %q", value, got, redacted)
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
