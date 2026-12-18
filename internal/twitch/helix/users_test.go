package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

func TestHelixUsersClientSuccessBatchesIDsAndLogins(t *testing.T) {
	var calls atomic.Int32
	server := helixServer(t, wantRequest{
		method: http.MethodGet,
		header: authHeaders,
		query:  url.Values{"id": {"42", "99"}, "login": {"viewer", "mod"}},
	}, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"data":[{"id":"42","login":"viewer","display_name":"Viewer","profile_image_url":"https://static-cdn.example/viewer.png"},{"id":"99","login":"mod","display_name":"Mod","profile_image_url":"https://static-cdn.example/mod.png"}]}`)
	})

	client := NewUsersClient(ClientConfig{
		Endpoint:   server.URL,
		ClientID:   "client-id",
		OAuthToken: "oauth:access-token",
	})

	users, err := client.GetUsers(t.Context(), broadcast.UserLookupRequest{
		UserIDs:    []string{"42", "42", "99"},
		UserLogins: []string{"Viewer", "viewer", "Mod"},
	})
	if err != nil {
		t.Fatalf("GetUsers error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("HTTP calls = %d, want 1", calls.Load())
	}
	if len(users) != 2 {
		t.Fatalf("users length = %d, want 2: %#v", len(users), users)
	}
	if users[0].UserID != "42" || users[0].Login != "viewer" || users[0].ProfileImageURL == "" {
		t.Fatalf("first user = %#v, want viewer avatar metadata", users[0])
	}
}

func TestHelixUsersClientMissingUsersReturnPartialData(t *testing.T) {
	server := helixServer(t, wantRequest{query: url.Values{"login": {"viewer", "missing"}}},
		reply(http.StatusOK, `{"data":[{"id":"42","login":"viewer","display_name":"Viewer","profile_image_url":"https://static-cdn.example/viewer.png"}]}`))

	client := NewUsersClient(ClientConfig{Endpoint: server.URL})
	users, err := client.GetUsers(t.Context(), broadcast.UserLookupRequest{
		UserLogins: []string{"viewer", "missing"},
	})
	if err != nil {
		t.Fatalf("GetUsers error = %v", err)
	}
	if len(users) != 1 || users[0].Login != "viewer" {
		t.Fatalf("users = %#v, want only returned Twitch user", users)
	}
}

func TestHelixUsersClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusInternalServerError, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewUsersClient(ClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.GetUsers(t.Context(), broadcast.UserLookupRequest{UserIDs: []string{"42"}})
	if err == nil {
		t.Fatal("GetUsers error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
	if !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("error = %q, want HTTP 500 detail", err.Error())
	}
}

// TestHelixUsersClientRateLimitLikeResponse retries a 429 read twice on a
// fake clock, each time waiting until Ratelimit-Reset, then reports the rate
// limit: three requests, two recorded waits, no real sleep.
func TestHelixUsersClientRateLimitLikeResponse(t *testing.T) {
	fixedNow := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	const resetIn = 30 * time.Second
	var hits atomic.Int32
	server := helixServer(t, wantRequest{}, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Ratelimit-Reset", strconv.FormatInt(fixedNow.Add(resetIn).Unix(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"status":429,"message":"rate limit exceeded"}`)
	})
	var waits []time.Duration
	record := func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}

	client := NewUsersClient(ClientConfig{Endpoint: server.URL, RetryPolicy: &RetryPolicy{
		MaxRetries: 2, Wait: true, Now: func() time.Time { return fixedNow }, WaitFunc: record,
	}})
	_, err := client.GetUsers(t.Context(), broadcast.UserLookupRequest{UserLogins: []string{"viewer"}})
	if err == nil {
		t.Fatal("GetUsers error = nil, want rate-limit-like error")
	}
	for _, want := range []string{"HTTP 429", "rate limit"} {
		if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(want)) {
			t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
		}
	}
	if got := hits.Load(); got != 3 {
		t.Errorf("server hits = %d, want 3: the first request and two retries", got)
	}
	if want := []time.Duration{resetIn, resetIn}; !slices.Equal(waits, want) {
		t.Errorf("waits = %v, want %v: each retry waits until Ratelimit-Reset", waits, want)
	}
}

func TestHelixUsersClientHonorsContextCancellation(t *testing.T) {
	started := make(chan struct{})
	server := helixServer(t, wantRequest{}, func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()

	client := NewUsersClient(ClientConfig{Endpoint: server.URL})
	_, err := client.GetUsers(ctx, broadcast.UserLookupRequest{UserIDs: []string{"42"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetUsers error = %v, want context.Canceled", err)
	}
}

func TestHelixUsersClientSkipsEmptyLookupWithoutHTTP(t *testing.T) {
	client := NewUsersClient(ClientConfig{
		Endpoint: "://bad-url",
	})
	users, err := client.GetUsers(t.Context(), broadcast.UserLookupRequest{})
	if err != nil {
		t.Fatalf("GetUsers error = %v", err)
	}
	if len(users) != 0 {
		t.Fatalf("users = %#v, want none", users)
	}
}

func TestHelixUsersClientSanitizesDisplayFields(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusOK, `{"data":[{"id":"42","login":"\u001b[31m\u001b]0;t\u0007viewer\u202e","display_name":"\u001b[2JViewer\u202e"}]}`))

	client := NewUsersClient(ClientConfig{Endpoint: server.URL})
	users, err := client.GetUsers(t.Context(), broadcast.UserLookupRequest{UserIDs: []string{"42"}})
	if err != nil {
		t.Fatalf("GetUsers error = %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("users = %#v, want 1 entry", users)
	}
	got := users[0]
	if got.Login != "[31m]0;tviewer" || got.DisplayName != "[2JViewer" {
		t.Fatalf("user = %#v, want sanitized login and display name", got)
	}
	if textsafe.NeedsSanitizing(got.Login) || textsafe.NeedsSanitizing(got.DisplayName) {
		t.Fatalf("user %#v is not display-safe", got)
	}
}
