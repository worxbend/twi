package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

func TestLocalLoginCallbackWaiterReceivesCallbackAndHidesSecrets(t *testing.T) {
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/twitch/callback", freeLocalPort(t))
	waiter, err := NewCallbackWaiter(redirectURI, secret.NewSecret("state-secret"))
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

	for name, target := range map[string]string{
		"callback":   redirectURI + "?code=callback-code&state=state-secret",
		"wrong path": strings.Replace(redirectURI, "/oauth/twitch/callback", "/wrong", 1),
	} {
		t.Run(name, func(t *testing.T) {
			response := sendCallback(t, target, "")
			wantHeaders := map[string]string{
				"Cache-Control":           "no-store",
				"Referrer-Policy":         "no-referrer",
				"X-Content-Type-Options":  "nosniff",
				"X-Frame-Options":         "DENY",
				"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
			}
			for header, want := range wantHeaders {
				if got := response.Header.Get(header); got != want {
					t.Fatalf("%s = %q, want %q", header, got, want)
				}
			}
		})
	}
}

func TestLocalLoginCallbackWaiterBoundsServerTimeouts(t *testing.T) {
	waiter, _ := startLoginCallbackWaiter(t)

	server := waiter.server
	if server.MaxHeaderBytes != 8<<10 {
		t.Fatalf("MaxHeaderBytes = %d, want %d", server.MaxHeaderBytes, 8<<10)
	}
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

func TestLocalLoginCallbackWaiterCloseForcesHeldConnectionAndWaits(t *testing.T) {
	waiter, _ := startLoginCallbackWaiter(t)
	waiter.shutdownTimeout = 30 * time.Millisecond

	conn, err := net.DialTimeout("tcp", waiter.callbackHost, time.Second)
	if err != nil {
		t.Fatalf("dial loopback callback server: %v", err)
	}
	defer conn.Close()

	// Send an incomplete HTTP request so the connection enters StateActive and
	// prevents graceful Shutdown from completing before the timeout.
	if _, err := io.WriteString(conn, "GET /oauth/twitch/callback HTTP/1.1\r\nHost: "+waiter.callbackHost+"\r\n"); err != nil {
		t.Fatalf("write partial request: %v", err)
	}
	// Let the server accept and start reading headers on the connection.
	time.Sleep(15 * time.Millisecond)

	err = waiter.Close()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close error = %v, want context.DeadlineExceeded fallback", err)
	}
	select {
	case <-waiter.serveDone:
	default:
		t.Fatal("Close returned while Serve goroutine was still running")
	}
}

func TestValidateLocalLoginRedirectURIRejectsInvalidURIs(t *testing.T) {
	for _, tc := range []struct {
		name string
		uri  string
	}{
		{"query string", "http://127.0.0.1:8080/callback?foo=bar"},
		{"empty query", "http://127.0.0.1:8080/callback?"},
		{"fragment", "http://127.0.0.1:8080/callback#frag"},
		{"port zero", "http://127.0.0.1:0/callback"},
		{"port above 65535", "http://127.0.0.1:65536/callback"},
		{"missing port", "http://127.0.0.1/callback"},
		{"userinfo", "http://user:pass@127.0.0.1:8080/callback"},
		{"https scheme", "https://127.0.0.1:8080/callback"},
		{"remote host", "http://example.com:8080/callback"},
		{"root path", "http://127.0.0.1:8080/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateLocalLoginRedirectURI(tc.uri); err == nil {
				t.Fatalf("validateLocalLoginRedirectURI(%q) = nil, want error", tc.uri)
			}
		})
	}
	if _, err := validateLocalLoginRedirectURI("http://127.0.0.1:65535/callback"); err != nil {
		t.Fatalf("validateLocalLoginRedirectURI valid port 65535 error = %v", err)
	}
}

// An empty expected state is refused before the waiter binds. The test holds
// the redirect port, so a waiter that listened first would fail to bind
// rather than refuse the state.
func TestNewLocalLoginCallbackWaiterRequiresExpectedState(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on ephemeral port: %v", err)
	}
	defer occupied.Close()
	redirectURI := "http://" + occupied.Addr().String() + "/oauth/twitch/callback"

	waiter, err := NewCallbackWaiter(redirectURI, secret.NewSecret(" "))

	if err == nil || err.Error() != "OAuth callback requires the login state" {
		if waiter != nil {
			_ = waiter.Close()
		}
		t.Fatalf("NewCallbackWaiter(empty state) error = %v, want the missing login state refusal", err)
	}
}

// startLoginCallbackWaiter starts a real loopback waiter that expects the
// state "state-secret" and closes it when the test ends.
func startLoginCallbackWaiter(t *testing.T) (*CallbackWaiter, string) {
	t.Helper()
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/twitch/callback", freeLocalPort(t))
	waiter, err := NewCallbackWaiter(redirectURI, secret.NewSecret("state-secret"))
	if err != nil {
		t.Fatalf("newLocalLoginCallbackWaiter returned error: %v", err)
	}
	t.Cleanup(func() { _ = waiter.Close() })
	return waiter, redirectURI
}

// completeLegitimateCallback sends the real Twitch redirect, requires it to
// be accepted, and returns what Wait hands to the login.
func completeLegitimateCallback(t *testing.T, waiter *CallbackWaiter, redirectURI string) auth.LoginCallback {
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
