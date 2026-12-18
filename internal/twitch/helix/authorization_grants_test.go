package helix

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/twitch"
)

func TestAppGrantLookupIsExplicitAndBounded(t *testing.T) {
	t.Parallel()
	server := helixServer(t, wantRequest{
		header: map[string]string{"Authorization": "Bearer app-token"},
		query:  url.Values{"user_id": {"sender", "broadcaster"}},
	}, reply(http.StatusOK, `{"data":[{"user_id":"sender","has_authorized":true,"scopes":["user:write:chat","user:bot"]},{"user_id":"broadcaster","has_authorized":false,"scopes":[]}]}`))
	client := NewAuthorizationClient(ClientConfig{Endpoint: server.URL, OAuthToken: "app-token"})
	grants, err := client.GetGrants(context.Background(), []string{"sender", "broadcaster"})
	if err != nil || len(grants) != 2 || grants[1].Authorized {
		t.Fatal(grants, err)
	}
	if grants[0].UserID != "sender" || !grants[0].Authorized || !slices.Equal(grants[0].Scopes, auth.Scopes("user:write:chat", "user:bot")) {
		t.Fatalf("grant fields lost: %+v", grants[0])
	}
	if _, err := client.GetGrants(context.Background(), make([]string, 11)); err == nil {
		t.Fatal("unbounded grant query")
	}
}

func TestAuthorizationClientGetGrantsClassifiesAuthFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status   int
		wantAuth bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusBadRequest, false},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := helixServer(t, wantRequest{}, reply(tc.status, ""))
			client := NewAuthorizationClient(ClientConfig{Endpoint: server.URL, OAuthToken: "app-token"})
			_, err := client.GetGrants(context.Background(), []string{"sender"})
			httpErr, ok := errors.AsType[*HTTPError](err)
			if !ok || httpErr.StatusCode != tc.status {
				t.Fatalf("GetGrants error = %v, want *HTTPError with status %d", err, tc.status)
			}
			if errors.Is(err, twitch.ErrAuthFailed) != tc.wantAuth {
				t.Fatalf("errors.Is(%v, twitch.ErrAuthFailed) = %v, want %v", err, !tc.wantAuth, tc.wantAuth)
			}
		})
	}
}
