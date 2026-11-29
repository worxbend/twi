package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

func TestLocalLoginCallbackWaiterReceivesCallbackAndHidesSecrets(t *testing.T) {
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/twitch/callback", freeLocalPort(t))
	waiter, err := newLocalLoginCallbackWaiter(redirectURI, secret.NewSecret("state-secret"))
	if err != nil {
		t.Fatalf("newLocalLoginCallbackWaiter returned error: %v", err)
	}
	defer waiter.Close()

	client := &http.Client{Timeout: time.Second}

	postResp, err := client.Post(redirectURI+"?code=post-code&state=state-secret", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST callback: %v", err)
	}
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want %d", postResp.StatusCode, http.StatusMethodNotAllowed)
	}
	_ = postResp.Body.Close()

	wrongPathResp, err := client.Get(strings.Replace(redirectURI, "/oauth/twitch/callback", "/wrong", 1) + "?code=wrong-code&state=state-secret")
	if err != nil {
		t.Fatalf("GET wrong path: %v", err)
	}
	if wrongPathResp.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong path status = %d, want %d", wrongPathResp.StatusCode, http.StatusNotFound)
	}
	_ = wrongPathResp.Body.Close()

	firstResp, err := client.Get(redirectURI + "?code=callback-code&state=state-secret")
	if err != nil {
		t.Fatalf("GET callback: %v", err)
	}
	firstBody, err := io.ReadAll(firstResp.Body)
	_ = firstResp.Body.Close()
	if err != nil {
		t.Fatalf("read callback response: %v", err)
	}
	if firstResp.StatusCode != http.StatusOK {
		t.Fatalf("callback status = %d, want %d; body=%q", firstResp.StatusCode, http.StatusOK, string(firstBody))
	}
	assertOutputDoesNotContain(t, string(firstBody), "callback-code", "state-secret")

	duplicateResp, err := client.Get(redirectURI + "?code=duplicate-code&state=state-secret")
	if err != nil {
		t.Fatalf("GET duplicate callback: %v", err)
	}
	if duplicateResp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate status = %d, want %d", duplicateResp.StatusCode, http.StatusConflict)
	}
	_ = duplicateResp.Body.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	callback, err := waiter.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait returned error: %v", err)
	}
	if callback.Code.Reveal() != "callback-code" || callback.State.Reveal() != "state-secret" || callback.ExpectedState.Reveal() != "state-secret" {
		t.Fatalf("callback = %#v, want received code/state with expected state", callback)
	}
}

// SEC-008: a forged callback must not take the one-shot slot, so the real
// Twitch redirect that follows still completes the login.
func TestLocalLoginCallbackWaiterRejectsWrongStateWithoutConsuming(t *testing.T) {
	waiter, redirectURI := startLoginCallbackWaiter(t)

	for _, query := range []string{
		"?code=attacker-code&state=wrong-state",
		"?code=attacker-code",
		"?code=attacker-code&state=",
		"?code=attacker-code&state=state-secre",
		"?error=access_denied&state=wrong-state",
	} {
		if status := sendCallback(t, redirectURI+query, "").StatusCode; status != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d, want %d", query, status, http.StatusBadRequest)
		}
	}

	callback := completeLegitimateCallback(t, waiter, redirectURI)
	if callback.Code.Reveal() != "callback-code" {
		t.Fatal("Wait returned a forged callback, want the legitimate one")
	}
}

func TestLocalLoginCallbackWaiterRejectsUnexpectedHostWithoutConsuming(t *testing.T) {
	waiter, redirectURI := startLoginCallbackWaiter(t)

	status := sendCallback(t, redirectURI+"?code=attacker-code&state=state-secret", "rebound.example:1337").StatusCode
	if status != http.StatusBadRequest {
		t.Fatalf("unexpected host status = %d, want %d", status, http.StatusBadRequest)
	}

	callback := completeLegitimateCallback(t, waiter, redirectURI)
	if callback.Code.Reveal() != "callback-code" {
		t.Fatal("Wait returned the wrong-host callback, want the legitimate one")
	}
}

func TestLocalLoginCallbackWaiterForwardsDenialWithMatchingState(t *testing.T) {
	waiter, redirectURI := startLoginCallbackWaiter(t)

	status := sendCallback(t, redirectURI+"?error=access_denied&error_description=denied&state=state-secret", "").StatusCode
	if status != http.StatusOK {
		t.Fatalf("denial status = %d, want %d", status, http.StatusOK)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	callback, err := waiter.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait returned error: %v", err)
	}
	if !callback.Denied() || callback.Error != "access_denied" || callback.ExpectedState.Reveal() != "state-secret" {
		t.Fatalf("callback = %#v, want the matching-state denial", callback)
	}
}

func TestLocalLoginCallbackWaiterResponseIsNotCachedOrReferred(t *testing.T) {
	_, redirectURI := startLoginCallbackWaiter(t)

	response := sendCallback(t, redirectURI+"?code=callback-code&state=state-secret", "")

	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if got := response.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", got)
	}
}

func TestLocalLoginCallbackWaiterBoundsServerTimeouts(t *testing.T) {
	waiter, _ := startLoginCallbackWaiter(t)

	server := waiter.server
	for name, got := range map[string]time.Duration{
		"ReadHeaderTimeout": server.ReadHeaderTimeout,
		"ReadTimeout":       server.ReadTimeout,
		"WriteTimeout":      server.WriteTimeout,
		"IdleTimeout":       server.IdleTimeout,
	} {
		if got <= 0 || got > 10*time.Second {
			t.Fatalf("%s = %s, want a bound in (0, 10s]", name, got)
		}
	}
}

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
	r.newLoginCallbackWaiter = func(redirectURI string, expectedState secret.Secret) (loginCallbackWaiter, error) {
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

// startLoginCallbackWaiter starts a real loopback waiter that expects the
// state "state-secret" and closes it when the test ends.
func startLoginCallbackWaiter(t *testing.T) (*localLoginCallbackWaiter, string) {
	t.Helper()
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/twitch/callback", freeLocalPort(t))
	waiter, err := newLocalLoginCallbackWaiter(redirectURI, secret.NewSecret("state-secret"))
	if err != nil {
		t.Fatalf("newLocalLoginCallbackWaiter returned error: %v", err)
	}
	t.Cleanup(func() { _ = waiter.Close() })
	return waiter, redirectURI
}

// completeLegitimateCallback sends the real Twitch redirect, requires it to
// be accepted, and returns what Wait hands to the login.
func completeLegitimateCallback(t *testing.T, waiter *localLoginCallbackWaiter, redirectURI string) auth.LoginCallback {
	t.Helper()
	if status := sendCallback(t, redirectURI+"?code=callback-code&state=state-secret", "").StatusCode; status != http.StatusOK {
		t.Fatalf("legitimate callback status = %d, want %d", status, http.StatusOK)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	callback, err := waiter.Wait(ctx)
	if err != nil {
		t.Fatalf("Wait returned error: %v", err)
	}
	return callback
}

// sendCallback sends a GET to rawURL, overriding the Host header when host is
// not empty, and returns the response with its body already closed.
func sendCallback(t *testing.T, rawURL, host string) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatalf("build callback request: %v", err)
	}
	if host != "" {
		request.Host = host
	}
	response, err := (&http.Client{Timeout: time.Second}).Do(request)
	if err != nil {
		t.Fatalf("GET callback: %v", err)
	}
	_ = response.Body.Close()
	return response
}
