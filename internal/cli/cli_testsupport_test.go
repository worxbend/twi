package cli

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/doctor"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// writeBrowserScript writes body as an executable fake browser at
// dir/browser and returns its path. It holds syscall.ForkLock for reading
// while the file is open: a fork in a parallel test would otherwise inherit
// the write descriptor and keep it until the child execs, and exec of the
// script would fail with ETXTBSY ("text file busy"). Every fork takes
// ForkLock for writing, so no child sees the descriptor.
func writeBrowserScript(t *testing.T, dir, body string) string {
	t.Helper()
	script := filepath.Join(dir, "browser")
	syscall.ForkLock.RLock()
	err := os.WriteFile(script, []byte(body), 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return script
}

// cliResult is the exit code and captured output of one runner.RunContext call.
type cliResult struct {
	code   int
	stdout string
	stderr string
}

// newTestRunner is newRunner with a private environment: a fresh HOME with
// its config and cache directories, plus environ. Tests never read the
// developer's shell, config or saved credentials, so they can run in parallel.
func newTestRunner(t *testing.T, environ ...string) *runner {
	t.Helper()
	home := t.TempDir()
	return newRunner(testDependencies(), append([]string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
	}, environ...))
}

// setEnv adds KEY=value entries to r's environment; a later entry wins.
func setEnv(r *runner, entries ...string) {
	r.environ = append(r.environ, entries...)
}

// runCLI runs args on r with empty standard input.
func runCLI(t *testing.T, r *runner, args ...string) cliResult {
	t.Helper()
	return runCLIWithInput(t, r, "", args...)
}

// runCLIWithInput runs args on r with stdin as standard input.
func runCLIWithInput(t *testing.T, r *runner, stdin string, args ...string) cliResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := r.RunContext(context.Background(), args, strings.NewReader(stdin), &stdout, &stderr)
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
	r.newLoginCallbackWaiter = func(_ string, expectedState secret.Secret) (credentials.CallbackWaiter, error) {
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
	r.newCredentialStore = func() (credentials.Store, error) {
		return store, nil
	}
	return store
}

// failingCredentialStore returns a store whose every operation fails with err.
func failingCredentialStore(err error) credentials.Store {
	return storagetest.FailingCredentialStore{Err: err}
}

func (r *runner) installValidLiveTokenValidator(t *testing.T, login string) *twitchtest.FakeTokenValidator {
	t.Helper()
	fake := twitchtest.NewFakeTokenValidator()
	fake.SetDefault(auth.TokenValidationResult{
		Status:   auth.TokenValidationValid,
		Identity: auth.TokenIdentity{Login: login},
		Scopes:   auth.RequiredChatScopes(),
	}, nil)

	r.newLiveTokenValidator = func() auth.TokenValidator {
		return fake
	}
	return fake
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

// writeStoredCredentialFixture saves record in the default credential file
// of r's environment.
func writeStoredCredentialFixture(t *testing.T, r *runner, record auth.SavedCredential) {
	t.Helper()
	store, err := storage.NewDefaultCredentialFileStore(paths.FromEnviron(r.environ))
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

func writeRawStoredCredentialFile(t *testing.T, r *runner, content string) {
	t.Helper()
	env := paths.FromEnviron(r.environ)
	if _, err := storage.NewDefaultCredentialFileStore(env); errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential-file fallback unsupported on this platform: %v", err)
	} else if err != nil {
		t.Fatalf("NewDefaultCredentialFileStore returned error: %v", err)
	}
	path, err := env.CredentialFile()
	if err != nil {
		t.Fatalf("CredentialFile returned error: %v", err)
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
