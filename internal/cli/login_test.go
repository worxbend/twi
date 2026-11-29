package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

// TestLoginRejectsUnknownCapabilityWithUsageExit pins that parseLoginFlags,
// not loginCapabilityScopes, rejects an unknown --capability: exit 2 with a
// clear message, before any config, browser or network work.
func TestLoginRejectsUnknownCapabilityWithUsageExit(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--capability", "bogus", "--dry-run"},
		{"--device", "--capability", "bogus", "--dry-run"},
	} {
		var stdout, stderr bytes.Buffer
		code := newTestRunner(t).runLoginContext(context.Background(), invocation{args: args, stdout: &stdout, stderr: &stderr})
		if code != 2 {
			t.Fatalf("args %q: code = %d, want 2", args, code)
		}
		if got := stderr.String(); got != "unknown login capability\n" {
			t.Fatalf("args %q: stderr = %q", args, got)
		}
		if stdout.Len() != 0 {
			t.Fatalf("args %q: stdout = %q, want empty", args, stdout.String())
		}
	}
}

// TestPrintLoginErrorSanitisesRemoteText pins T-183: a login error can carry
// remote text (a token endpoint body, a callback description) to stderr. The
// printer strips terminal controls before redacting, keeps the prose around
// "code:" readable, and still redacts a secret an escape byte tried to split.
func TestPrintLoginErrorSanitisesRemoteText(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	err := errors.New("exchange Twitch OAuth code: Twitch returned HTTP 400: \x1b]0;pwned\x07 split\x1bsecret")

	printLoginError(&stderr, "login", err, secret.NewRedactor(secret.NewSecret("splitsecret")))

	got := stderr.String()
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("stderr = %q, want terminal controls removed", got)
	}
	if strings.Contains(got, "splitsecret") {
		t.Fatal("stderr leaked a secret split by an escape byte")
	}
	if !strings.Contains(got, "login: exchange Twitch OAuth code: Twitch returned HTTP 400") {
		t.Fatalf("stderr = %q, want the error prose kept", got)
	}
}

func TestLoginHelp(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	run := runCLI(t, r, "login", "--help")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"twi login", "chat:read", "chat:edit", "not printed", "credential store", "TWI_TWITCH_CLIENT_ID"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("login help output missing %q: %q", want, run.stdout)
		}
	}
	if run.stderr != "" {
		t.Fatalf("stderr = %q, want empty", run.stderr)
	}
}

func TestLoginDryRunExplainsFlowAndRedactsSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:access-secret")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=refresh-secret")

	run := runCLI(t, r,
		"login",
		"--config", t.TempDir()+"/missing.toml",
		"--redirect-uri", "http://127.0.0.1:17643/oauth/twitch/callback?state=state-secret&client_secret=client-secret&code=callback-code",
		"--dry-run",
	)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{
		"dry run",
		"chat:read",
		"chat:edit",
		"Redirect URI: http://127.0.0.1:17643/oauth/twitch/callback?state=<redacted>&client_secret=<redacted>&code=<redacted>",
		"Client ID: present",
		"Client secret: present",
		"saved privately",
		"saved credentials",
	} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("dry-run output missing %q: %q", want, run.stdout)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "client-secret", "oauth:access-secret", "access-secret", "refresh-secret", "state-secret", "callback-code")
}

func TestLoginUsesConfiguredRedirectURLWhenFlagNotExplicit(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`twitch_redirect_url = "http://127.0.0.1:9999/custom/callback"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	run := runCLI(t, r, "login", "--config", cfgPath, "--dry-run")
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "Redirect URI: http://127.0.0.1:9999/custom/callback") {
		t.Fatalf("dry-run output missing configured redirect URL:\n%s", run.stdout)
	}
}

func TestLoginExplicitRedirectURIFlagOverridesConfig(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte(`twitch_redirect_url = "http://127.0.0.1:9999/custom/callback"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	run := runCLI(t, r,
		"login", "--config", cfgPath, "--dry-run",
		"--redirect-uri", "http://127.0.0.1:1234/flag/callback",
	)
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "Redirect URI: http://127.0.0.1:1234/flag/callback") {
		t.Fatalf("dry-run output missing explicit flag redirect URI:\n%s", run.stdout)
	}
}

func TestLoginWriteDefaultConfigCreatesFileOnlyWhenMissing(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")

	run := runCLI(t, r, "login", "--config", cfgPath, "--dry-run", "--write-default-config")
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if _, err := os.Stat(cfgPath); err == nil {
		t.Fatal("config file was written during --dry-run, want no write")
	}

	// The exit code is deliberately ignored: --write-default-config writes the
	// file and reports it, but login itself still exits non-zero without a
	// client ID/secret. This case is about the file, not the exit status.
	run = runCLI(t, r, "login", "--config", cfgPath, "--write-default-config")
	if !strings.Contains(run.stdout, "Default config written to") {
		t.Fatalf("stdout missing write confirmation: %q", run.stdout)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile error = %v", err)
	}
	if !strings.Contains(string(data), `theme_name = "claude"`) {
		t.Fatalf("written default config missing expected key:\n%s", data)
	}

	if err := os.WriteFile(cfgPath, append(data, []byte("# user edit\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	run = runCLI(t, r, "login", "--config", cfgPath, "--write-default-config")
	if !strings.Contains(run.stdout, "already exists") {
		t.Fatalf("stdout missing already-exists message: %q", run.stdout)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), "# user edit") {
		t.Fatal("existing config file was overwritten, want it preserved untouched")
	}
}

func TestLoginDryRunIgnoresMalformedStoredCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	writeRawStoredCredentialFile(t, r, `{"version":1,"twitch":{"access_token":"oauth:stored-secret","expires_at":"oauth:bad-time"}}`)

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml", "--dry-run")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "Twitch OAuth login dry run") {
		t.Fatalf("dry-run output missing heading: %q", run.stdout)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:stored-secret", "stored-secret", "oauth:bad-time", "bad-time")
}

func TestLoginCompletesFakeFlowSavesCredentialsWithoutPrintingTokens(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	credentialStore := installMemoryCredentialStore(r)
	login := installFakeLogin(t, r,
		withAuthorizationURL("https://auth.example/authorize?client_id=client-id&state=state-secret"),
		expiringIn(time.Minute),
	)
	login.flow.QueueComplete(fakeLoginSuccess("oauth:access-secret", "refresh-secret"), nil)
	r.newLoginCallbackWaiter = func(redirectURI string, _ secret.Secret) (loginCallbackWaiter, error) {
		if redirectURI != defaultLoginRedirectURI {
			t.Fatalf("redirect URI = %q, want %q", redirectURI, defaultLoginRedirectURI)
		}
		return login.waiter, nil
	}

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if login.openedURL != "https://auth.example/authorize?client_id=client-id&state=state-secret" {
		t.Fatalf("opened URL = %q, want fake auth URL", login.openedURL)
	}
	if !login.waiter.closed {
		t.Fatal("callback waiter was not closed")
	}
	requests := login.flow.BeginRequests()
	if len(requests) != 1 {
		t.Fatalf("begin requests = %d, want 1", len(requests))
	}
	if requests[0].ClientID != "client-id" || requests[0].ClientSecret.Reveal() != "client-secret" {
		t.Fatalf("begin request config = %#v, want configured client", requests[0])
	}
	saves := credentialStore.SavedRecords()
	if len(saves) != 1 {
		t.Fatalf("saved credential records = %d, want 1", len(saves))
	}
	if saves[0].Login != "viewer" || saves[0].ClientID != "client-id" {
		t.Fatalf("saved credential identity = %#v, want viewer/client-id", saves[0])
	}
	if saves[0].AccessToken.Reveal() != "oauth:access-secret" || saves[0].RefreshToken.Reveal() != "refresh-secret" {
		t.Fatal("saved credential tokens did not match login result")
	}
	for _, want := range []string{"Starting Twitch OAuth login", "chat:read", "chat:edit", "Login succeeded for Twitch user: viewer", "Refresh token: received", "Credentials saved"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("login output missing %q: %q", want, run.stdout)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr,
		"client-secret", "state-secret", "callback-code", "oauth:access-secret", "access-secret", "refresh-secret", "https://auth.example")
}

func TestLoginDebugLogRedactsOAuthFlowSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	logPath := filepath.Join(t.TempDir(), "debug.log")

	installMemoryCredentialStore(r)
	login := installFakeLogin(t, r,
		withAuthorizationURL("https://auth.example/authorize?client_id=client-id&state=state-secret&client_secret=client-secret"),
		expiringIn(time.Minute),
	)
	login.flow.QueueComplete(fakeLoginSuccess("oauth:access-secret", "refresh-secret"), nil)

	run := runCLI(t, r,
		"login",
		"--config", t.TempDir()+"/missing.toml",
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
	for _, want := range []string{
		`"event":"cli.login.start","flow":"browser"`,
		`"event":"cli.login.begin_succeeded","flow":"browser"`,
		`"event":"cli.login.callback_received","flow":"browser"`,
		`"event":"cli.login.complete_succeeded","flow":"browser"`,
		`"event":"cli.login.save_succeeded","flow":"browser"`,
		`"event":"cli.login.complete","flow":"browser"`,
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
	assertOutputDoesNotContain(t, output,
		"client-secret", "state-secret", "callback-code", "oauth:access-secret", "access-secret", "refresh-secret", "https://auth.example")
}

func TestLoginOverwritesMalformedStoredCredentialsWithoutPrintingTokens(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	writeRawStoredCredentialFile(t, r, `{"version":1,"twitch":{"access_token":"oauth:old-stored-secret","expires_at":"oauth:bad-time"}}`)

	login := installFakeLogin(t, r)
	login.flow.QueueComplete(fakeLoginSuccess("new-access-secret", "new-refresh-secret"), nil)

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	store, err := storage.NewDefaultCredentialFileStore(paths.FromEnviron(r.environ))
	if err != nil {
		t.Fatalf("NewDefaultCredentialFileStore returned error: %v", err)
	}
	record, ok, err := store.LoadCredentials(context.Background())
	if err != nil {
		t.Fatalf("LoadCredentials after login returned error: %v", err)
	}
	if !ok {
		t.Fatal("LoadCredentials after login ok = false, want saved credentials")
	}
	if record.AccessToken.Reveal() != "new-access-secret" || record.RefreshToken.Reveal() != "new-refresh-secret" {
		t.Fatalf("saved tokens = (%q, %q), want new login tokens", record.AccessToken.Reveal(), record.RefreshToken.Reveal())
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr,
		"client-secret", "state-secret", "callback-code", "new-access-secret", "new-refresh-secret", "old-stored-secret", "oauth:bad-time", "https://auth.example")
}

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
