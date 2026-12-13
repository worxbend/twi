package cli

import (
	"fmt"
	"testing"

	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
)

func TestNewLocalLoginCallbackWaiterRequiresExpectedState(t *testing.T) {
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/twitch/callback", freeLocalPort(t))

	waiter, err := newLocalLoginCallbackWaiter(redirectURI, secret.NewSecret(" "))

	if err == nil {
		_ = waiter.Close()
		t.Fatal("newLocalLoginCallbackWaiter accepted an empty expected state")
	}
}

// Twitch may redirect at once for an app the user already authorized, so the
// waiter must know the state before the browser opens.
func TestLoginGivesCallbackWaiterTheStateBeforeOpeningBrowser(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	installMemoryCredentialStore(r)
	login := installFakeLogin(t, r)
	login.flow.QueueComplete(fakeLoginSuccess("oauth:access-secret", "refresh-secret"), nil)
	fixtureWaiter := r.newLoginCallbackWaiter
	var stateAtCreation string
	r.newLoginCallbackWaiter = func(redirectURI string, expectedState secret.Secret) (credentials.CallbackWaiter, error) {
		if login.openedURL != "" {
			t.Fatal("callback waiter was created after the browser opened")
		}
		stateAtCreation = expectedState.Reveal()
		return fixtureWaiter(redirectURI, expectedState)
	}

	run := runCLI(t, r, "login", "--config", t.TempDir()+"/missing.toml")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if stateAtCreation != "state-secret" {
		t.Fatal("callback waiter did not receive the login challenge state")
	}
	calls := login.flow.CompleteCalls()
	if len(calls) != 1 || calls[0].ExpectedState.Reveal() != "state-secret" {
		t.Fatal("CompleteLogin did not receive the waiter's expected state")
	}
}
