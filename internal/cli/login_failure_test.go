package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

func TestLoginCredentialSaveFailureIsRedacted(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	installMemoryCredentialStore(r).SetErrors(nil, errors.New("cannot write oauth:access-secret refresh_token=refresh-secret client_secret=client-secret"), nil)
	login := installFakeLogin(t, r)
	login.flow.QueueComplete(fakeLoginSuccess("oauth:access-secret", "refresh-secret"), nil)

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 7 {
		t.Fatalf("Run returned %d, want 7; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "save credentials:") || !strings.Contains(run.stderr, secret.RedactedSecret) {
		t.Fatalf("stderr missing redacted save failure: %q", run.stderr)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "client-secret", "state-secret", "callback-code", "oauth:access-secret", "access-secret", "refresh-secret", "https://auth.example")
}

func TestLoginUnsupportedCredentialFileFallbackFailsBeforeBrowser(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	r.newCredentialStore = func() (credentials.Store, error) {
		return nil, fmt.Errorf("%w: credential-file fallback is disabled on non-Unix builds; use environment variables or a private flat config file; oauth:storage-secret state=state-secret client_secret=client-secret", storage.ErrUnsupportedCredentialFilePlatform)
	}
	flowStarted := false
	r.newLoginFlow = func() auth.LoginFlow {
		flowStarted = true
		return authtest.NewFakeLoginFlow()
	}
	browserOpened := false
	r.openLoginBrowser = func(context.Context, string) error {
		browserOpened = true
		return nil
	}

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 7 {
		t.Fatalf("Run returned %d, want 7; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if flowStarted || browserOpened {
		t.Fatalf("login started OAuth flow=%v browser=%v, want credential storage preflight to stop first", flowStarted, browserOpened)
	}
	for _, want := range []string{"prepare credential storage", "disabled on non-Unix builds", "environment variables", "private flat config file"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "client-secret", "storage-secret", "state-secret")
}

func TestLoginCancellationIsClearAndRedacted(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	installFakeLogin(t, r)
	r.newLoginContext = func(context.Context, time.Duration) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx, func() {}
	}

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 1 {
		t.Fatalf("Run returned %d, want 1; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "start login: login canceled") {
		t.Fatalf("stderr missing cancellation: %q", run.stderr)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "client-secret")
}

// CLI-021: the login deadline derives from the command context, so an
// interrupted command stops the OAuth flow before it starts.
func TestLoginCanceledParentNeverStartsFlow(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	store := installMemoryCredentialStore(r)
	login := installFakeLogin(t, r)
	login.flow.QueueComplete(fakeLoginSuccess("access", "refresh"), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer

	code := r.runLoginContext(ctx, invocation{args: []string{"--config", t.TempDir() + "/missing.toml"}, stdout: &stdout, stderr: &stderr})

	if code != 1 || len(store.SavedRecords()) != 0 {
		t.Fatalf("Run returned %d with %d saved records, want 1 and none; stderr=%q", code, len(store.SavedRecords()), stderr.String())
	}
	if !strings.Contains(stderr.String(), "start login: login canceled") {
		t.Fatalf("stderr missing cancellation: %q", stderr.String())
	}
}

func TestLoginUnsupportedCallbackFailsClearly(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml", "--redirect-uri", "https://example.com/callback")

	if run.code != 2 {
		t.Fatalf("Run returned %d, want 2; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	for _, want := range []string{"prepare login callback", "localhost", "127.0.0.1"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "client-secret")
}

func TestLoginBrowserFailureRedactsAuthorizationURLAndState(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	installFakeLogin(t, r, withAuthorizationURL("https://auth.example/authorize?state=state-secret&client_secret=client-secret"))
	r.openLoginBrowser = func(context.Context, string) error {
		return errors.New("cannot open https://auth.example/authorize?state=state-secret&client_secret=client-secret")
	}

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 1 {
		t.Fatalf("Run returned %d, want 1; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "open browser:") {
		t.Fatalf("stderr missing browser error: %q", run.stderr)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "client-secret", "state-secret", "https://auth.example")
}

func TestLoginOAuthFailureIsRedacted(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	login := installFakeLogin(t, r)
	login.flow.QueueComplete(auth.LoginResult{}, errors.New("provider rejected authorization_code=callback-code state=state-secret access_token=oauth:access-secret refresh_token=refresh-secret client_secret=client-secret"))

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 1 {
		t.Fatalf("Run returned %d, want 1; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "complete login:") || !strings.Contains(run.stderr, secret.RedactedSecret) {
		t.Fatalf("stderr missing redacted OAuth failure: %q", run.stderr)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr,
		"client-secret", "state-secret", "callback-code", "oauth:access-secret", "access-secret", "refresh-secret", "https://auth.example")
}
