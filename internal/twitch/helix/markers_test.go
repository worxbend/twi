package helix

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

func TestHelixMarkersClientCreateStreamMarker(t *testing.T) {
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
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
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"123","created_at":"2026-07-14T20:00:00Z","description":"hype moment","position_seconds":244,"URL":"https://twitch.tv/videos/1?t=4m4s"}]}`)
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{
		Endpoint:   server.URL,
		ClientID:   "client-id",
		OAuthToken: "oauth:access-token",
	})
	marker, err := client.CreateStreamMarker(t.Context(), "123", "hype moment")
	if err != nil {
		t.Fatalf("CreateStreamMarker error = %v", err)
	}
	want := broadcast.StreamMarker{
		ID:              "123",
		CreatedAt:       time.Date(2026, 7, 14, 20, 0, 0, 0, time.UTC),
		Description:     "hype moment",
		PositionSeconds: 244,
		URL:             "https://twitch.tv/videos/1?t=4m4s",
	}
	if marker != want {
		t.Fatalf("marker = %#v, want %#v", marker, want)
	}
	if gotBody["user_id"] != "123" || gotBody["description"] != "hype moment" {
		t.Fatalf("request body = %#v, want user_id=123 description=hype moment", gotBody)
	}
}

func TestHelixMarkersClientCreateStreamMarkerMissingUserID(t *testing.T) {
	client := NewMarkersClient(MarkersClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.CreateStreamMarker(t.Context(), "  ", ""); err == nil {
		t.Fatal("CreateStreamMarker error = nil, want missing broadcaster ID error")
	}
}

func TestHelixMarkersClientGetStreamMarkersReturnsMostRecentVideo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("user_id"); got != "123" {
			t.Errorf("user_id = %q, want 123", got)
			http.Error(w, "bad user_id", http.StatusBadRequest)
			return
		}
		if got := r.URL.Query().Get("first"); got != "20" {
			t.Errorf("first = %q, want 20", got)
			http.Error(w, "bad first", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"user_id":"123","user_name":"streamer","videos":[{"video_id":"v1","markers":[{"id":"m1","created_at":"2026-07-14T20:00:00Z","description":"first","position_seconds":10,"URL":"https://twitch.tv/videos/v1?t=10s"},{"id":"m2","created_at":"2026-07-14T20:05:00Z","description":"","position_seconds":300,"URL":"https://twitch.tv/videos/v1?t=5m"}]}]}]}`)
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{Endpoint: server.URL})
	markers, err := client.GetStreamMarkers(t.Context(), "123", 0)
	if err != nil {
		t.Fatalf("GetStreamMarkers error = %v", err)
	}
	if len(markers) != 2 || markers[0].ID != "m1" || markers[1].ID != "m2" {
		t.Fatalf("markers = %#v, want [m1, m2]", markers)
	}
}

func TestHelixMarkersClientGetStreamMarkersNoVideos(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"user_id":"123","user_name":"streamer","videos":[]}]}`)
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{Endpoint: server.URL})
	markers, err := client.GetStreamMarkers(t.Context(), "123", 20)
	if err != nil {
		t.Fatalf("GetStreamMarkers error = %v", err)
	}
	if len(markers) != 0 {
		t.Fatalf("markers = %#v, want empty", markers)
	}
}

func TestHelixMarkersClientMissingScopeIsDetectable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized","status":401,"message":"Missing scope: channel:manage:broadcast"}`)
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
	_, err := client.CreateStreamMarker(t.Context(), "123", "")
	if err == nil {
		t.Fatal("CreateStreamMarker error = nil, want 401 error")
	}
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}

	_, err = client.GetStreamMarkers(t.Context(), "123", 20)
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true for GetStreamMarkers 401", err)
	}
}

func TestHelixMarkersClientNoVideoFoundIsDetectable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Not Found","status":404,"message":"Unable to find user's most recent Video/VOD ID. Please ensure you are passing the correct user ID!"}`)
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{Endpoint: server.URL})
	_, err := client.GetStreamMarkers(t.Context(), "123", 20)
	if err == nil {
		t.Fatal("GetStreamMarkers error = nil, want 404 error")
	}
	if !broadcast.IsNoVideoFound(err) {
		t.Fatalf("IsNoVideoFound(%v) = false, want true", err)
	}
	if broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = true, want false for a 404", err)
	}
}

func TestHelixMarkersClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "server saw oauth:access-token and Bearer bearer-secret")
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.CreateStreamMarker(t.Context(), "123", "")
	if err == nil {
		t.Fatal("CreateStreamMarker error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}

func TestHelixMarkersClientSanitizesDisplayFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"data":[{"id":"123","created_at":"2026-07-14T20:00:00Z","description":"\u001b[31mhype\u202e","position_seconds":10,"URL":"\u001b]0;x\u0007https://twitch.tv/videos/1\u202e"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"user_id":"123","user_name":"streamer","videos":[{"video_id":"v1","markers":[{"id":"m1","created_at":"2026-07-14T20:00:00Z","description":"\u001b[2Jfirst\u202e","position_seconds":10,"URL":"\u001b[31m\u001b]0;u\u0007https://twitch.tv/videos/v1\u202e"}]}]}]}`)
	}))
	defer server.Close()

	client := NewMarkersClient(MarkersClientConfig{Endpoint: server.URL})
	created, err := client.CreateStreamMarker(t.Context(), "123", "hype")
	if err != nil {
		t.Fatalf("CreateStreamMarker error = %v", err)
	}
	if created.Description != "[31mhype" || created.URL != "]0;xhttps://twitch.tv/videos/1" {
		t.Fatalf("created = %#v, want sanitized description and URL", created)
	}
	if textsafe.NeedsSanitizing(created.Description) || textsafe.NeedsSanitizing(created.URL) {
		t.Fatalf("created marker %#v is not display-safe", created)
	}

	listed, err := client.GetStreamMarkers(t.Context(), "123", 20)
	if err != nil {
		t.Fatalf("GetStreamMarkers error = %v", err)
	}
	if len(listed) != 1 || listed[0].Description != "[2Jfirst" || listed[0].URL != "[31m]0;uhttps://twitch.tv/videos/v1" {
		t.Fatalf("listed = %#v, want sanitized marker", listed)
	}
	if textsafe.NeedsSanitizing(listed[0].Description) || textsafe.NeedsSanitizing(listed[0].URL) {
		t.Fatalf("listed marker %#v is not display-safe", listed[0])
	}
}
