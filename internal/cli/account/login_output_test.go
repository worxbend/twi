package account

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
)

func TestPrintSuccessUsesRedactDisplay(t *testing.T) {
	var out bytes.Buffer
	redactor := secret.NewRedactor(secret.NewSecret("splitsecret"))
	result := auth.LoginResult{
		Identity: auth.Identity{Login: "bob\x1b]0;title\x07\u202e split\x1bsecret"},
		Scopes:   []auth.Scope{"chat:read", "scope\x1b[31m"},
	}

	PrintSuccess(&out, result, redactor, "")

	got := out.String()
	for _, bad := range []string{"\x1b", "\x07", "\u202e", "splitsecret"} {
		if strings.Contains(got, bad) {
			t.Fatalf("PrintSuccess output leaked %q:\n%s", bad, got)
		}
	}
	if !strings.Contains(got, secret.RedactedSecret) {
		t.Fatalf("PrintSuccess output missing redaction marker:\n%s", got)
	}
}

func TestLoginStartLogsRedirectURIViaURLFields(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "debug.log")
	var stdout, stderr bytes.Buffer
	h := Hooks{}

	code := h.Login(context.Background(), Invocation{
		Args: []string{
			"--dry-run",
			"--config", filepath.Join(t.TempDir(), "missing.toml"),
			"--redirect-uri", "http://user:secretpass@localhost:1337/cb?access_token=tok123",
			"--debug-log",
			"--debug-log-path", logPath,
		},
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if code != exitOK {
		t.Fatalf("Login dry-run returned %d, want %d; stderr=%q", code, exitOK, stderr.String())
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read debug log: %v", err)
	}
	output := string(data)
	for _, bad := range []string{"secretpass", "tok123", `"redirect_uri":`, "/cb?"} {
		if strings.Contains(output, bad) {
			t.Fatalf("debug log leaked %q:\n%s", bad, output)
		}
	}
	for _, want := range []string{
		`"event":"cli.login.start"`,
		`"redirect_uri_present":true`,
		`"redirect_uri_scheme":"http"`,
		`"redirect_uri_host":"localhost"`,
		`"redirect_uri_has_userinfo":true`,
		`"redirect_uri_has_credential_marker":true`,
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
}

func TestReporterFailureUsesRedactDisplay(t *testing.T) {
	var logBuf, stderr bytes.Buffer
	reporter := &Reporter{
		Stderr:   &stderr,
		logger:   debuglog.New(&logBuf, debuglog.Options{Enabled: true}),
		redactor: secret.NewRedactor(secret.NewSecret("splitsecret")),
		Flow:     "oauth",
	}

	err := errors.New("boom split\x1bsecret https://user:url\x1bpass@example.com/cb\x07")
	reporter.failure(context.Background(), "complete_failed", "complete login", err)

	for name, output := range map[string]string{"debuglog": logBuf.String(), "stderr": stderr.String()} {
		for _, bad := range []string{"splitsecret", "urlpass", "\x1b", "\x07", `\u001b`, `\u0007`} {
			if strings.Contains(output, bad) {
				t.Fatalf("%s leaked %q:\n%s", name, bad, output)
			}
		}
		if !strings.Contains(output, "%3Credacted%3E@example.com") {
			t.Fatalf("%s missing redacted URL userinfo:\n%s", name, output)
		}
	}
}

// TestLoginDryRunNamesAnUnusableRedirectURI: the dry run shows why the
// callback listener would refuse the redirect URI, and still exits 0.
func TestLoginDryRunNamesAnUnusableRedirectURI(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ uri, want string }{
		{"https://example.com:1337/cb", "Redirect URI: https://example.com:1337/cb (invalid: redirect URI must use http with localhost or 127.0.0.1)\n"},
		{"http://localhost:1337/cb", "Redirect URI: http://localhost:1337/cb\n"},
	} {
		var stdout, stderr bytes.Buffer
		code := Hooks{}.Login(context.Background(), Invocation{
			Args:   []string{"--dry-run", "--config", filepath.Join(t.TempDir(), "missing.toml"), "--redirect-uri", tt.uri},
			Stdout: &stdout,
			Stderr: &stderr,
		})
		if code != exitOK || !strings.Contains(stdout.String(), tt.want) {
			t.Fatalf("login --dry-run --redirect-uri %s = %d\n%s%s\nwant a line %q", tt.uri, code, stdout.String(), stderr.String(), tt.want)
		}
	}
}
