package helix

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

func TestHelixMarkersClientCreateStreamMarker(t *testing.T) {
	var gotBody map[string]any
	server := helixServer(t, wantRequest{method: http.MethodPost, header: authHeaders}, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"123","created_at":"2026-07-14T20:00:00Z","description":"hype moment","position_seconds":244,"URL":"https://twitch.tv/videos/1?t=4m4s"}]}`)
	})

	client := NewMarkersClient(ClientConfig{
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
	client := NewMarkersClient(ClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.CreateStreamMarker(t.Context(), "  ", ""); err == nil {
		t.Fatal("CreateStreamMarker error = nil, want missing broadcaster ID error")
	}
}

func TestHelixMarkersClientGetStreamMarkersReturnsMostRecentVideo(t *testing.T) {
	server := helixServer(t, wantRequest{query: url.Values{"user_id": {"123"}, "first": {"20"}}},
		reply(http.StatusOK, `{"data":[{"user_id":"123","user_name":"streamer","videos":[{"video_id":"v1","markers":[{"id":"m1","created_at":"2026-07-14T20:00:00Z","description":"first","position_seconds":10,"URL":"https://twitch.tv/videos/v1?t=10s"},{"id":"m2","created_at":"2026-07-14T20:05:00Z","description":"","position_seconds":300,"URL":"https://twitch.tv/videos/v1?t=5m"}]}]}]}`))

	client := NewMarkersClient(ClientConfig{Endpoint: server.URL})
	markers, err := client.GetStreamMarkers(t.Context(), "123", 0)
	if err != nil {
		t.Fatalf("GetStreamMarkers error = %v", err)
	}
	if len(markers) != 2 || markers[0].ID != "m1" || markers[1].ID != "m2" {
		t.Fatalf("markers = %#v, want [m1, m2]", markers)
	}
}

func TestHelixMarkersClientGetStreamMarkersNoVideos(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusOK, `{"data":[{"user_id":"123","user_name":"streamer","videos":[]}]}`))

	client := NewMarkersClient(ClientConfig{Endpoint: server.URL})
	markers, err := client.GetStreamMarkers(t.Context(), "123", 20)
	if err != nil {
		t.Fatalf("GetStreamMarkers error = %v", err)
	}
	if len(markers) != 0 {
		t.Fatalf("markers = %#v, want empty", markers)
	}
}

func TestHelixMarkersClientMissingScopeIsDetectable(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusUnauthorized, `{"error":"Unauthorized","status":401,"message":"Missing scope: channel:manage:broadcast"}`))

	client := NewMarkersClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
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
	server := helixServer(t, wantRequest{}, reply(http.StatusNotFound, `{"error":"Not Found","status":404,"message":"Unable to find user's most recent Video/VOD ID. Please ensure you are passing the correct user ID!"}`))

	client := NewMarkersClient(ClientConfig{Endpoint: server.URL})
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
	server := helixServer(t, wantRequest{}, reply(http.StatusForbidden, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewMarkersClient(ClientConfig{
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
	server := helixServer(t, wantRequest{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"data":[{"id":"123","created_at":"2026-07-14T20:00:00Z","description":"\u001b[31mhype\u202e","position_seconds":10,"URL":"\u001b]0;x\u0007https://twitch.tv/videos/1\u202e"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"user_id":"123","user_name":"streamer","videos":[{"video_id":"v1","markers":[{"id":"m1","created_at":"2026-07-14T20:00:00Z","description":"\u001b[2Jfirst\u202e","position_seconds":10,"URL":"\u001b[31m\u001b]0;u\u0007https://twitch.tv/videos/v1\u202e"}]}]}]}`)
	})

	client := NewMarkersClient(ClientConfig{Endpoint: server.URL})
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
