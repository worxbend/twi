package helix

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestHelixStreamsClientReturnsLiveAndOfflineChannels(t *testing.T) {
	server := helixServer(t, wantRequest{
		method: http.MethodGet,
		header: authHeaders,
		query:  url.Values{"user_login": {"alpha", "beta"}},
	}, reply(http.StatusOK, `{"data":[{"user_login":"alpha","type":"live","started_at":"2026-07-12T18:00:00Z","viewer_count":42}]}`))

	client := NewStreamsClient(ClientConfig{
		Endpoint:   server.URL,
		ClientID:   "client-id",
		OAuthToken: "oauth:access-token",
	})

	results, err := client.GetStreams(t.Context(), []string{"Alpha", "alpha", "Beta"})
	if err != nil {
		t.Fatalf("GetStreams error = %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v, want 2 entries (alpha, beta)", results)
	}
	alpha, beta := results[0], results[1]
	if alpha.UserLogin != "alpha" || !alpha.Live || alpha.ViewerCount != 42 {
		t.Fatalf("alpha = %#v, want live with viewer_count 42", alpha)
	}
	wantStarted := time.Date(2026, 7, 12, 18, 0, 0, 0, time.UTC)
	if !alpha.StartedAt.Equal(wantStarted) {
		t.Fatalf("alpha.StartedAt = %v, want %v", alpha.StartedAt, wantStarted)
	}
	if beta.UserLogin != "beta" || beta.Live || !beta.StartedAt.IsZero() {
		t.Fatalf("beta = %#v, want offline with zero StartedAt", beta)
	}
}

func TestHelixStreamsClientEmptyLoginsSkipNetwork(t *testing.T) {
	client := NewStreamsClient(ClientConfig{Endpoint: "http://unused.invalid"})
	results, err := client.GetStreams(t.Context(), nil)
	if err != nil || results != nil {
		t.Fatalf("GetStreams(nil) = (%#v, %v), want (nil, nil)", results, err)
	}
}

func TestHelixStreamsClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusInternalServerError, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewStreamsClient(ClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.GetStreams(t.Context(), []string{"alpha"})
	if err == nil {
		t.Fatal("GetStreams error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}
