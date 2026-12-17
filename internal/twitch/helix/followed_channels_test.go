package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

func TestHelixFollowedChannelsClientGetFollowedChannels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("user_id"); got != "123" {
			t.Errorf("user_id = %q, want 123", got)
			http.Error(w, "bad user_id", http.StatusBadRequest)
			return
		}
		if got := r.URL.Query().Get("first"); got != "100" {
			t.Errorf("first = %q, want 100", got)
			http.Error(w, "bad first", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"total":1,"data":[{"broadcaster_id":"55","broadcaster_login":"alpha","broadcaster_name":"Alpha","followed_at":"2026-07-14T22:22:08Z"}],"pagination":{}}`)
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL})
	followed, err := client.GetFollowedChannels(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetFollowedChannels error = %v", err)
	}
	want := broadcast.FollowedChannel{
		BroadcasterID:    "55",
		BroadcasterLogin: "alpha",
		BroadcasterName:  "Alpha",
		FollowedAt:       time.Date(2026, 7, 14, 22, 22, 8, 0, time.UTC),
	}
	if len(followed.Channels) != 1 || followed.Channels[0] != want {
		t.Fatalf("followed = %#v, want [%#v]", followed.Channels, want)
	}
	if followed.Partial {
		t.Fatal("Partial = true for a single-page list, want false")
	}
}

// Twitch pages the follow list 100 at a time; the picker needs the whole
// list, so the cursor is followed until it runs out.
func TestHelixFollowedChannelsClientFollowsCursorAndDeduplicates(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			if got := r.URL.Query().Get("after"); got != "" {
				t.Errorf("first page after = %q, want empty", got)
				http.Error(w, "bad after", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"data":[{"broadcaster_login":"alpha"},{"broadcaster_login":"beta"}],"pagination":{"cursor":"page2"}}`)
		default:
			if got := r.URL.Query().Get("after"); got != "page2" {
				t.Errorf("second page after = %q, want page2", got)
				http.Error(w, "bad after", http.StatusBadRequest)
				return
			}
			// "beta" repeats across pages when the follow list shifts
			// mid-walk; the picker must not show it twice.
			fmt.Fprint(w, `{"data":[{"broadcaster_login":"beta"},{"broadcaster_login":"gamma"}],"pagination":{}}`)
		}
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL})
	followed, err := client.GetFollowedChannels(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetFollowedChannels error = %v", err)
	}
	if followed.Partial {
		t.Fatal("Partial = true after Twitch sent no further cursor, want false")
	}
	logins := make([]string, 0, len(followed.Channels))
	for _, entry := range followed.Channels {
		logins = append(logins, entry.BroadcasterLogin)
	}
	if len(logins) != 3 || logins[0] != "alpha" || logins[1] != "beta" || logins[2] != "gamma" {
		t.Fatalf("logins = %#v, want [alpha beta gamma]", logins)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
}

// NET-019: the followed walk had no repeated-cursor guard, so a server that
// returned the same cursor forever cost all maxFollowedChannelPages requests.
// The picker still gets the channels seen so far.
func TestHelixFollowedChannelsClientStopsOnRepeatedCursor(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `{"data":[{"broadcaster_login":"alpha"}],"pagination":{"cursor":"stuck"}}`)
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL})
	followed, err := client.GetFollowedChannels(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetFollowedChannels error = %v, want the partial list", err)
	}
	if len(followed.Channels) != 1 || followed.Channels[0].BroadcasterLogin != "alpha" {
		t.Fatalf("followed = %#v, want [alpha] once", followed.Channels)
	}
	if !followed.Partial {
		t.Fatal("Partial = false after a repeated cursor stopped the walk, want true")
	}
	if got := requests.Load(); got > 2 {
		t.Fatalf("requests = %d, want at most 2", got)
	}
}

// The page cap keeps an account with thousands of follows from hanging the
// picker; hitting it returns what was read rather than an error.
func TestHelixFollowedChannelsClientReturnsPartialListAtPageCap(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		fmt.Fprintf(w, `{"data":[{"broadcaster_login":"user%d"}],"pagination":{"cursor":"page%d"}}`, n, n+1)
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL})
	followed, err := client.GetFollowedChannels(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetFollowedChannels error = %v, want the partial list", err)
	}
	if len(followed.Channels) != maxFollowedChannelPages || requests.Load() != maxFollowedChannelPages {
		t.Fatalf("followed = %d entries after %d requests, want %d of each", len(followed.Channels), requests.Load(), maxFollowedChannelPages)
	}
	if !followed.Partial {
		t.Fatal("Partial = false after the page cap stopped the walk, want true")
	}
}

// T-215: a page that times out after earlier pages arrived keeps the channels
// already read and marks the list partial, so the picker can say it is short
// rather than presenting a prefix as the whole follow list.
func TestHelixFollowedChannelsClientReturnsPartialListOnLaterPageTimeout(t *testing.T) {
	tests := []struct {
		name     string
		cfg      func(endpoint string) FollowedChannelsClientConfig
		deadline time.Duration
	}{
		{
			name: "request timeout",
			cfg: func(endpoint string) FollowedChannelsClientConfig {
				return FollowedChannelsClientConfig{Endpoint: endpoint, RequestTimeout: 50 * time.Millisecond}
			},
			deadline: 3 * time.Second,
		},
		{
			name: "caller deadline",
			cfg: func(endpoint string) FollowedChannelsClientConfig {
				return FollowedChannelsClientConfig{Endpoint: endpoint}
			},
			deadline: 200 * time.Millisecond,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					fmt.Fprint(w, `{"data":[{"broadcaster_login":"alpha"}],"pagination":{"cursor":"page2"}}`)
					return
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), tt.deadline)
			defer cancel()

			followed, err := NewFollowedChannelsClient(tt.cfg(server.URL)).GetFollowedChannels(ctx, "123")

			if err != nil {
				t.Fatalf("GetFollowedChannels error = %v, want the partial list", err)
			}
			if len(followed.Channels) != 1 || followed.Channels[0].BroadcasterLogin != "alpha" || !followed.Partial {
				t.Fatalf("followed = %#v, want [alpha] marked partial", followed)
			}
		})
	}
}

// With nothing read yet a timeout has no list to return, so it stays an error.
func TestHelixFollowedChannelsClientFirstPageTimeoutIsAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL, RequestTimeout: 50 * time.Millisecond})
	if _, err := client.GetFollowedChannels(t.Context(), "123"); err == nil {
		t.Fatal("GetFollowedChannels error = nil, want the first-page timeout")
	}
}

// A cancelled walk is the caller giving up, not a short list; it stays an
// error even after a page arrived.
func TestHelixFollowedChannelsClientCancelledWalkIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			fmt.Fprint(w, `{"data":[{"broadcaster_login":"alpha"}],"pagination":{"cursor":"page2"}}`)
			return
		}
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()

	_, err := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL}).GetFollowedChannels(ctx, "123")

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetFollowedChannels error = %v, want context.Canceled", err)
	}
}

func TestHelixFollowedChannelsClientMissingUserID(t *testing.T) {
	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.GetFollowedChannels(t.Context(), "  "); err == nil {
		t.Fatal("GetFollowedChannels error = nil, want missing user ID error")
	}
}

func TestHelixFollowedChannelsClientMissingScopeIsDetectable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized","status":401,"message":"Missing scope: user:read:follows"}`)
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL})
	_, err := client.GetFollowedChannels(t.Context(), "123")
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}
}

func TestHelixFollowedChannelsClientRedactsToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"message":"boom"}`)
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:supersecrettoken",
	})
	_, err := client.GetFollowedChannels(t.Context(), "123")
	if err == nil {
		t.Fatal("GetFollowedChannels error = nil, want HTTP 500 error")
	}
	if got := err.Error(); strings.Contains(got, "supersecrettoken") {
		t.Fatalf("error leaked the OAuth token: %s", got)
	}
}

func TestHelixFollowedChannelsClientSanitizesDisplayFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"total":1,"data":[{"broadcaster_id":"55","broadcaster_login":"\u001b[31m\u001b]0;t\u0007alpha\u202e","broadcaster_name":"\u001b[2JAlpha\u202e","followed_at":"2026-07-14T22:22:08Z"}],"pagination":{}}`)
	}))
	defer server.Close()

	client := NewFollowedChannelsClient(FollowedChannelsClientConfig{Endpoint: server.URL})
	followed, err := client.GetFollowedChannels(t.Context(), "123")
	if err != nil {
		t.Fatalf("GetFollowedChannels error = %v", err)
	}
	if len(followed.Channels) != 1 {
		t.Fatalf("followed = %#v, want 1 entry", followed.Channels)
	}
	got := followed.Channels[0]
	if got.BroadcasterLogin != "[31m]0;talpha" || got.BroadcasterName != "[2JAlpha" {
		t.Fatalf("followed entry = %#v, want sanitized login and name", got)
	}
	if textsafe.NeedsSanitizing(got.BroadcasterLogin) || textsafe.NeedsSanitizing(got.BroadcasterName) {
		t.Fatalf("followed entry %#v is not display-safe", got)
	}
}
