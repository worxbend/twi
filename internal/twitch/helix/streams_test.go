package helix

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestHelixStreamsClientReturnsLiveAndOfflineChannels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
			http.Error(w, "bad method", http.StatusBadRequest)
			return
		}
		if got := r.Header.Get("Client-Id"); got != "client-id" {
			t.Errorf("Client-Id = %q, want client-id", got)
			http.Error(w, "bad client id", http.StatusBadRequest)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer access-token" {
			t.Errorf("Authorization = %q, want Bearer access-token", got)
			http.Error(w, "bad auth", http.StatusBadRequest)
			return
		}
		logins := r.URL.Query()["user_login"]
		if !reflect.DeepEqual(logins, []string{"alpha", "beta"}) {
			t.Errorf("logins = %#v, want lowercase unique logins", logins)
			http.Error(w, "bad logins", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"user_login":"alpha","type":"live","started_at":"2026-07-12T18:00:00Z","viewer_count":42}]}`)
	}))
	defer server.Close()

	client := NewStreamsClient(StreamsClientConfig{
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
	client := NewStreamsClient(StreamsClientConfig{Endpoint: "http://unused.invalid"})
	results, err := client.GetStreams(t.Context(), nil)
	if err != nil || results != nil {
		t.Fatalf("GetStreams(nil) = (%#v, %v), want (nil, nil)", results, err)
	}
}

func TestHelixStreamsClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "server saw oauth:access-token and Bearer bearer-secret")
	}))
	defer server.Close()

	client := NewStreamsClient(StreamsClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.GetStreams(t.Context(), []string{"alpha"})
	if err == nil {
		t.Fatal("GetStreams error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}
