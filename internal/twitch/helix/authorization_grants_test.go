package helix

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAppGrantLookupIsExplicitAndBounded(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Query()["user_id"]) != 2 || r.Header.Get("Authorization") != "Bearer app-token" {
			t.Error("grant identity request lost")
		}
		_, _ = w.Write([]byte(`{"data":[{"user_id":"sender","has_authorized":true,"scopes":["user:write:chat","user:bot"]},{"user_id":"broadcaster","has_authorized":false,"scopes":[]}]}`))
	}))
	defer server.Close()
	client := NewAuthorizationClient(ClientConfig{Endpoint: server.URL, OAuthToken: "app-token"})
	grants, err := client.GetGrants(context.Background(), []string{"sender", "broadcaster"})
	if err != nil || len(grants) != 2 || grants[1].Authorized {
		t.Fatal(grants, err)
	}
	if _, err := client.GetGrants(context.Background(), make([]string, 11)); err == nil {
		t.Fatal("unbounded grant query")
	}
}
