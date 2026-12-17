package auth

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/secret"
)

func TestTwitchOAuthLoginFlowValidateDoesNotFollowRedirectsOrMutateClient(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			forwarded := false
			target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				forwarded = true
			}))
			defer target.Close()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
					return
				}
				http.Redirect(w, r, target.URL, status)
			}))
			defer server.Close()

			callerClient := &http.Client{}
			flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
				AuthorizeEndpoint: server.URL + "/authorize",
				TokenEndpoint:     server.URL + "/token",
				ValidateEndpoint:  server.URL + "/validate",
				HTTPClient:        callerClient,
			})
			challenge, err := flow.BeginLogin(context.Background(), LoginRequest{
				ClientID:     "client-id",
				ClientSecret: secret.NewSecret("client-secret"),
				RedirectURI:  "http://127.0.0.1/callback",
				State:        secret.NewSecret("state-secret"),
			})
			if err != nil {
				t.Fatalf("BeginLogin error = %v", err)
			}

			_, err = flow.CompleteLogin(context.Background(), LoginCallback{
				Code:          secret.NewSecret("callback-code"),
				State:         secret.NewSecret("state-secret"),
				ExpectedState: challenge.State,
			})
			if err == nil || forwarded {
				t.Fatalf("CompleteLogin err = %v forwarded = %t, want redirect refused", err, forwarded)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
				t.Fatalf("error = %q, want HTTP %d", err.Error(), status)
			}
			if callerClient.CheckRedirect != nil {
				t.Fatal("caller HTTPClient.CheckRedirect was mutated")
			}
		})
	}
}

func TestTwitchOAuthLoginFlowSanitizesValidatedIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			fmt.Fprint(w, `{"access_token":"access-token","refresh_token":"refresh-token","expires_in":3600,"scope":["chat:read","chat:edit"],"token_type":"bearer"}`)
			return
		}
		fmt.Fprint(w, `{"client_id":"client-id","login":"\u001b[31mviewer\u202e","scopes":["chat:read","chat:edit"],"user_id":"\u001b]0;title\u000742","expires_in":3590}`)
	}))
	defer server.Close()

	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: server.URL + "/authorize",
		TokenEndpoint:     server.URL + "/token",
		ValidateEndpoint:  server.URL + "/validate",
	})
	challenge, err := flow.BeginLogin(context.Background(), LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}

	result, err := flow.CompleteLogin(context.Background(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err != nil {
		t.Fatalf("CompleteLogin error = %v", err)
	}
	want := Identity{UserID: "]0;title42", Login: "[31mviewer"}
	if result.Identity != want {
		t.Fatalf("identity = %#v, want %#v", result.Identity, want)
	}
	assertTextDoesNotLeak(t, result.Identity.Login+result.Identity.UserID, "\x1b", "\x07", "\u202e")
}

func TestNoRedirectClientAvoidsDefaultClientAndNeverMutatesCaller(t *testing.T) {
	defaulted := noRedirectClient(nil)
	if defaulted == http.DefaultClient {
		t.Fatal("noRedirectClient(nil) returned http.DefaultClient")
	}
	if defaulted.Timeout != defaultOAuthRequestTimeout {
		t.Fatalf("default timeout = %v, want %v", defaulted.Timeout, defaultOAuthRequestTimeout)
	}
	if err := defaulted.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("CheckRedirect = %v, want http.ErrUseLastResponse", err)
	}

	caller := &http.Client{}
	copied := noRedirectClient(caller)
	if copied == caller {
		t.Fatal("noRedirectClient returned caller pointer instead of shallow copy")
	}
	if caller.CheckRedirect != nil {
		t.Fatal("noRedirectClient mutated caller.CheckRedirect")
	}
	if err := copied.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("copied CheckRedirect = %v, want http.ErrUseLastResponse", err)
	}
}

func TestValidateAccessTokenClampsExpiresInOverflowAndSanitizesFields(t *testing.T) {
	now := time.Date(2026, 7, 2, 14, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w,
			`{"client_id":"\u001b[31mclient-id\u202e","login":"viewer","scopes":["chat:read","\u001b[32mchat:edit\u0007"],"user_id":"42","expires_in":%d}`,
			int64(math.MaxInt64),
		)
	}))
	defer server.Close()

	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		ValidateEndpoint: server.URL,
		Now:              func() time.Time { return now },
	})
	validated, err := flow.validateAccessToken(context.Background(), secret.NewSecret("access-token"), secret.NewRedactor())
	if err != nil {
		t.Fatalf("validateAccessToken error = %v", err)
	}
	if !validated.ExpiresAt.After(now) {
		t.Fatalf("ExpiresAt = %v, want clamped future time after %v", validated.ExpiresAt, now)
	}
	if validated.ClientID != "[31mclient-id" {
		t.Fatalf("ClientID = %q, want %q", validated.ClientID, "[31mclient-id")
	}
	wantScopes := []Scope{"chat:read", "[32mchat:edit"}
	if !reflect.DeepEqual(validated.Scopes, wantScopes) {
		t.Fatalf("Scopes = %#v, want %#v", validated.Scopes, wantScopes)
	}
	assertTextDoesNotLeak(t, validated.ClientID+strings.Join(ScopeValues(validated.Scopes), " "), "\x1b", "\x07", "\u202e")
}
