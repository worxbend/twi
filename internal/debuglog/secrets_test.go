package debuglog

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/secret"
)

// Failure messages in this file never print the log: it would hold the
// fixture secret the test is checking for.

func TestSecretAddedLaterIsRedactedByEarlierCopies(t *testing.T) {
	t.Parallel()
	const rotated = "rotatedtokenfixture"
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})
	transportCopy := logger.WithSecrets(secret.NewSecret("startuptokenfixture"))

	logger.AddSecrets(secret.NewSecret(rotated))
	transportCopy.Log(t.Context(), "test.copy", slog.String("error", "rejected "+rotated))

	if strings.Contains(buf.String(), rotated) {
		t.Fatal("a copy taken before AddSecrets wrote the later secret unredacted")
	}
}

func TestOAuthHeaderSecretIsRedacted(t *testing.T) {
	t.Parallel()
	const token = "headertokenfixture0123456789"
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})

	logger.Log(t.Context(), "test.header", slog.String("request", "Authorization: OAuth "+token))

	output := buf.String()
	if strings.Contains(output, token) {
		t.Fatal("debug log wrote the token from an Authorization: OAuth header")
	}
	if !strings.Contains(output, "Authorization: OAuth "+secret.RedactedSecret) {
		t.Fatal("debug log dropped the header name along with the token")
	}
}

func TestOAuthProseIsNotRedactedAsSecret(t *testing.T) {
	t.Parallel()
	const prose = "OAuth token invalid; run twi login for required capability"
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})

	logger.Log(t.Context(), "test.prose", slog.String("error", prose))

	if !strings.Contains(buf.String(), prose) {
		t.Fatalf("debug log changed prose that holds no token; want %q kept", prose)
	}
}

func TestZeroLoggerAcceptsSecretsAndStillRedactsPatterns(t *testing.T) {
	t.Parallel()
	var logger Logger

	logger.AddSecrets(secret.NewSecret("ignoredfixture"))

	if got := logger.WithSecrets(secret.NewSecret("ignoredfixture")).Redact("Bearer abc"); got != "Bearer "+secret.RedactedSecret {
		t.Fatalf("disabled logger Redact = %q, want the bearer pattern still applied", got)
	}
}

func TestAddSecretsIsSafeDuringLogging(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 200 {
			logger.AddSecrets(secret.NewSecret("concurrentfixture"))
		}
	})
	for range 200 {
		logger.Log(t.Context(), "test.concurrent", slog.String("error", "concurrentfixture"))
	}
	wg.Wait()
	buf.Reset()

	logger.Log(t.Context(), "test.after", slog.String("error", "concurrentfixture"))

	if strings.Contains(buf.String(), "concurrentfixture") {
		t.Fatal("a record logged after AddSecrets returned was not redacted")
	}
}

func TestLoggerRedactDisplayStripsControlSplitSecretsAndURLCredentials(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := New(&buf, Options{
		Enabled: true,
		Secrets: []secret.Secret{secret.NewSecret("splitsecret")},
	})

	logger.Log(t.Context(), "test.controls",
		slog.String("split", "bad \x1b[31msplit\x1bsecret\x07"),
		slog.String("url", "dial https://user:url\x1bpass@example.com/path"),
		slog.String("basic", "Authorization:\x1b Basic dXNlcjpwYXNz"),
	)

	output := buf.String()
	for _, bad := range []string{"splitsecret", "urlpass", "dXNlcjpwYXNz", `\u001b`, `\u0007`} {
		if strings.Contains(output, bad) {
			t.Fatalf("debug log leaked %q", bad)
		}
	}
	if !strings.Contains(output, "%3Credacted%3E@example.com") {
		t.Fatal("debug log missing redacted URL userinfo")
	}
}
