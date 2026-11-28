package cli

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/auth/authtest"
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
	expectedState auth.Secret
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
		challenge.AuthorizationURL = auth.NewSecret(rawURL)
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
		AuthorizationURL: auth.NewSecret("https://auth.example/authorize?state=state-secret"),
		State:            auth.NewSecret("state-secret"),
		Scopes:           auth.RequiredChatScopes(),
	}
	for _, opt := range opts {
		opt(&challenge)
	}
	fixture := &loginFixture{
		flow: authtest.NewFakeLoginFlow(),
		waiter: &fakeLoginCallbackWaiter{callback: auth.LoginCallback{
			Code:  auth.NewSecret("callback-code"),
			State: auth.NewSecret("state-secret"),
		}},
	}
	fixture.flow.QueueBegin(challenge, nil)
	r.newLoginFlow = func() auth.LoginFlow {
		return fixture.flow
	}
	r.newLoginCallbackWaiter = func(_ string, expectedState auth.Secret) (loginCallbackWaiter, error) {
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
			AccessToken:  auth.NewSecret(accessToken),
			RefreshToken: auth.NewSecret(refreshToken),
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
