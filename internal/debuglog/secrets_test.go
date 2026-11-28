package debuglog

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/secret"
)

// Failure messages in this file never print the log: it would hold the
// fixture secret the test is checking for.

func TestSecretAddedLaterIsRedactedByEarlierCopies(t *testing.T) {
	const rotated = "rotatedtokenfixture"
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})
	transportCopy := logger.WithSecrets(secret.NewSecret("startuptokenfixture"))

	logger.AddSecrets(secret.NewSecret(rotated))
	transportCopy.Log(context.Background(), "test.copy", slog.String("error", "rejected "+rotated))

	if strings.Contains(buf.String(), rotated) {
		t.Fatal("a copy taken before AddSecrets wrote the later secret unredacted")
	}
}

func TestOAuthHeaderSecretIsRedacted(t *testing.T) {
	const token = "headertokenfixture0123456789"
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})

	logger.Log(context.Background(), "test.header", slog.String("request", "Authorization: OAuth "+token))

	output := buf.String()
	if strings.Contains(output, token) {
		t.Fatal("debug log wrote the token from an Authorization: OAuth header")
	}
	if !strings.Contains(output, "Authorization: OAuth "+Redacted) {
		t.Fatal("debug log dropped the header name along with the token")
	}
}

func TestOAuthProseIsNotRedactedAsSecret(t *testing.T) {
	const prose = "OAuth token invalid; run twi login for required capability"
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})

	logger.Log(context.Background(), "test.prose", slog.String("error", prose))

	if !strings.Contains(buf.String(), prose) {
		t.Fatalf("debug log changed prose that holds no token; want %q kept", prose)
	}
}

func TestZeroLoggerAcceptsSecretsAndStillRedactsPatterns(t *testing.T) {
	var logger Logger

	logger.AddSecrets(secret.NewSecret("ignoredfixture"))

	if got := logger.WithSecrets(secret.NewSecret("ignoredfixture")).Redact("Bearer abc"); got != "Bearer "+Redacted {
		t.Fatalf("disabled logger Redact = %q, want the bearer pattern still applied", got)
	}
}

func TestAddSecretsIsSafeDuringLogging(t *testing.T) {
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 200 {
			logger.AddSecrets(secret.NewSecret("concurrentfixture"))
		}
	}()
	for range 200 {
		logger.Log(context.Background(), "test.concurrent", slog.String("error", "concurrentfixture"))
	}
	wg.Wait()
	buf.Reset()

	logger.Log(context.Background(), "test.after", slog.String("error", "concurrentfixture"))

	if strings.Contains(buf.String(), "concurrentfixture") {
		t.Fatal("a record logged after AddSecrets returned was not redacted")
	}
}
