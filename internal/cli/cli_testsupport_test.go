package cli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// cliResult is the exit code and captured output of one runner.Run call.
type cliResult struct {
	code   int
	stdout string
	stderr string
}

func runCLI(t *testing.T, r *runner, args ...string) cliResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := r.Run(args, &stdout, &stderr)
	return cliResult{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// loginFixture holds the fakes installFakeLogin wires into a runner.
type loginFixture struct {
	flow      *authtest.FakeLoginFlow
	waiter    *fakeLoginCallbackWaiter
	openedURL string
}

type fakeLoginCallbackWaiter struct {
	callback      auth.LoginCallback
	expectedState secret.Secret
	err           error
	closed        bool
}

func (w *fakeLoginCallbackWaiter) Wait(ctx context.Context) (auth.LoginCallback, error) {
	if err := ctx.Err(); err != nil {
		return auth.LoginCallback{}, err
	}
	if w.err != nil {
		return auth.LoginCallback{}, w.err
	}
	callback := w.callback
	if !callback.ExpectedState.Present() {
		callback.ExpectedState = w.expectedState
	}
	return callback, nil
}

func (w *fakeLoginCallbackWaiter) Close() error {
	w.closed = true
	return nil
}

type loginChallengeOption func(*auth.LoginChallenge)

func withAuthorizationURL(rawURL string) loginChallengeOption {
	return func(challenge *auth.LoginChallenge) {
		challenge.AuthorizationURL = secret.NewSecret(rawURL)
	}
}

func expiringIn(lifetime time.Duration) loginChallengeOption {
	return func(challenge *auth.LoginChallenge) {
		challenge.ExpiresAt = time.Now().Add(lifetime)
	}
}

// installFakeLogin replaces the runner's OAuth flow, callback waiter and
// browser opener with fakes. One challenge is queued; each test queues the
// completion outcome it needs on the returned fixture's flow.
func installFakeLogin(t *testing.T, r *runner, opts ...loginChallengeOption) *loginFixture {
	t.Helper()
	challenge := auth.LoginChallenge{
		AuthorizationURL: secret.NewSecret("https://auth.example/authorize?state=state-secret"),
		State:            secret.NewSecret("state-secret"),
		Scopes:           auth.RequiredChatScopes(),
	}
	for _, opt := range opts {
		opt(&challenge)
	}
	fixture := &loginFixture{
		flow: authtest.NewFakeLoginFlow(),
		waiter: &fakeLoginCallbackWaiter{callback: auth.LoginCallback{
			Code:  secret.NewSecret("callback-code"),
			State: secret.NewSecret("state-secret"),
		}},
	}
	fixture.flow.QueueBegin(challenge, nil)
	r.newLoginFlow = func() auth.LoginFlow {
		return fixture.flow
	}
	r.newLoginCallbackWaiter = func(_ string, expectedState secret.Secret) (loginCallbackWaiter, error) {
		fixture.waiter.expectedState = expectedState
		return fixture.waiter, nil
	}
	r.openLoginBrowser = func(_ context.Context, targetURL string) error {
		fixture.openedURL = targetURL
		return nil
	}
	return fixture
}

// fakeLoginSuccess is a completed login for Twitch user "viewer" with both
// chat scopes and the given tokens.
func fakeLoginSuccess(accessToken, refreshToken string) auth.LoginResult {
	return auth.LoginResult{
		Identity: auth.Identity{UserID: "42", Login: "viewer"},
		Tokens: auth.TokenSet{
			AccessToken:  secret.NewSecret(accessToken),
			RefreshToken: secret.NewSecret(refreshToken),
			Scopes:       auth.RequiredChatScopes(),
		},
		Scopes: auth.RequiredChatScopes(),
	}
}

func installMemoryCredentialStore(r *runner) *storagetest.MemoryCredentialStore {
	store := storagetest.NewMemoryCredentialStore()
	r.newCredentialStore = func() (storage.CredentialStore, error) {
		return store, nil
	}
	return store
}

// failingCredentialStore returns a store whose every operation fails with err.
func failingCredentialStore(err error) storage.CredentialStore {
	return storagetest.FailingCredentialStore{Err: err}
}

func (r *runner) installValidLiveTokenValidator(t *testing.T, login string) *twitchtest.FakeTokenValidator {
	t.Helper()
	fake := twitchtest.NewFakeTokenValidator()
	fake.SetDefault(twitch.TokenValidationResult{
		Status:   twitch.TokenValidationValid,
		Identity: twitch.TokenIdentity{Login: login},
		Scopes:   twitch.RequiredIRCScopes(),
	}, nil)

	r.newLiveTokenValidator = func() twitch.TokenValidator {
		return fake
	}
	return fake
}

func TestMain(m *testing.M) {

	dir, err := os.MkdirTemp("", "twi-cli-test-config-")
	if err != nil {
		panic(err)
	}
	cacheDir, err := os.MkdirTemp("", "twi-cli-test-cache-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_CONFIG_HOME", dir); err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_CACHE_HOME", cacheDir); err != nil {
		panic(err)
	}
	_ = os.Setenv("TWI_DEBUG_LOG", "")
	_ = os.Setenv("TWI_DEBUG_LOG_PATH", "")
	code := m.Run()
	_ = os.RemoveAll(dir)
	_ = os.RemoveAll(cacheDir)
	os.Exit(code)
}

func doctorCheck(t *testing.T, report doctor.Report, name string) doctor.Check {
	t.Helper()
	for _, check := range report.Checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("doctor report missing check %q: %#v", name, report.Checks)
	return doctor.Check{}
}

func freeLocalPort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on ephemeral port: %v", err)
	}
	defer listener.Close()

	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener addr = %T, want *net.TCPAddr", listener.Addr())
	}
	return addr.Port
}

func assertOutputDoesNotContain(t *testing.T, output string, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(output, value) {
			t.Fatalf("output leaked %q: %s", value, output)
		}
	}
}

func clearTwitchCredentialEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"TWI_TWITCH_USERNAME",
		"TWI_TWITCH_OAUTH_TOKEN",
		"TWI_TWITCH_REFRESH_TOKEN",
		"TWI_TWITCH_CLIENT_ID",
		"TWI_TWITCH_CLIENT_SECRET",
		"TWITCH_USERNAME",
		"TWITCH_ACCESS_TOKEN",
		"TWITCH_REFRESH_TOKEN",
		"TWITCH_CLIENT_ID",
		"TWITCH_CLIENT_SECRET",
	} {
		t.Setenv(key, "")
	}
}

// clearTWIEnv blanks every TWI_/TWITCH_ variable present in the environment,
// so tests that assert on config-file values are not affected by whatever a
// developer shell happens to export. Blank values are enough: config.Load
// skips empty env entries exactly as if they were unset.
func clearTWIEnv(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if strings.HasPrefix(key, "TWI_") || strings.HasPrefix(key, "TWITCH_") {
			t.Setenv(key, "")
		}
	}
}

func writeStoredCredentialFixture(t *testing.T, record storage.CredentialRecord) {
	t.Helper()
	store, err := storage.NewDefaultCredentialFileStore()
	if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential-file fallback unsupported on this platform: %v", err)
	}
	if err != nil {
		t.Fatalf("NewDefaultCredentialFileStore returned error: %v", err)
	}
	if err := store.SaveCredentials(context.Background(), record); err != nil {
		t.Fatalf("SaveCredentials fixture returned error: %v", err)
	}
}

func writeRawStoredCredentialFile(t *testing.T, content string) {
	t.Helper()
	if _, err := storage.NewDefaultCredentialFileStore(); errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential-file fallback unsupported on this platform: %v", err)
	} else if err != nil {
		t.Fatalf("NewDefaultCredentialFileStore returned error: %v", err)
	}
	path, err := storage.DefaultCredentialFilePath()
	if err != nil {
		t.Fatalf("DefaultCredentialFilePath returned error: %v", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, storage.CredentialDirectoryMode); err != nil {
		t.Fatalf("mkdir credential dir: %v", err)
	}
	if err := os.Chmod(dir, storage.CredentialDirectoryMode); err != nil {
		t.Fatalf("chmod credential dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), storage.CredentialFileMode); err != nil {
		t.Fatalf("write credential file: %v", err)
	}
	if err := os.Chmod(path, storage.CredentialFileMode); err != nil {
		t.Fatalf("chmod credential file: %v", err)
	}
}
