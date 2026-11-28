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
)

func TestLocalLoginCallbackWaiterReceivesCallbackAndHidesSecrets(t *testing.T) {
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/twitch/callback", freeLocalPort(t))
	waiter, err := newLocalLoginCallbackWaiter(redirectURI)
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
	callback, err := waiter.Wait(ctx, auth.NewSecret("state-secret"))
	if err != nil {
		t.Fatalf("Wait returned error: %v", err)
	}
	if callback.Code.Reveal() != "callback-code" || callback.State.Reveal() != "state-secret" || callback.ExpectedState.Reveal() != "state-secret" {
		t.Fatalf("callback = %#v, want received code/state with expected state", callback)
	}
}
