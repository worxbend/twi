package helix

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
)

func TestHelixClipsClientCreateClip(t *testing.T) {
	var gotBody map[string]any
	server := helixServer(t, wantRequest{method: http.MethodPost, header: authHeaders}, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"clip123","edit_url":"https://clips.twitch.tv/clip123/edit"}]}`)
	})

	client := NewClipsClient(ClientConfig{
		Endpoint:   server.URL,
		ClientID:   "client-id",
		OAuthToken: "oauth:access-token",
	})
	clip, err := client.CreateClip(t.Context(), "123")
	if err != nil {
		t.Fatalf("CreateClip error = %v", err)
	}
	want := broadcast.Clip{ID: "clip123", EditURL: "https://clips.twitch.tv/clip123/edit"}
	if clip != want {
		t.Fatalf("clip = %#v, want %#v", clip, want)
	}
	if gotBody["broadcaster_id"] != "123" {
		t.Fatalf("request body = %#v, want broadcaster_id=123", gotBody)
	}
}

func TestHelixClipsClientCreateClipMissingBroadcasterID(t *testing.T) {
	client := NewClipsClient(ClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.CreateClip(t.Context(), "  "); err == nil {
		t.Fatal("CreateClip error = nil, want missing broadcaster ID error")
	}
}

func TestHelixClipsClientMissingScopeIsDetectable(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusUnauthorized, `{"error":"Unauthorized","status":401,"message":"Missing scope: clips:edit"}`))

	client := NewClipsClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
	_, err := client.CreateClip(t.Context(), "123")
	if err == nil {
		t.Fatal("CreateClip error = nil, want 401 error")
	}
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}
}

func TestHelixClipsClientNotLiveIsDetectable(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusNotFound, `{"error":"Not Found","status":404,"message":"broadcaster not streaming"}`))

	client := NewClipsClient(ClientConfig{Endpoint: server.URL})
	_, err := client.CreateClip(t.Context(), "123")
	if err == nil {
		t.Fatal("CreateClip error = nil, want 404 error")
	}
	if !broadcast.IsClipCreationUnavailable(err) {
		t.Fatalf("IsClipCreationUnavailable(%v) = false, want true", err)
	}
	if broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = true, want false for a 404", err)
	}
}

func TestHelixClipsClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusForbidden, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewClipsClient(ClientConfig{
		Endpoint:   server.URL,
		OAuthToken: "oauth:access-token",
	})
	_, err := client.CreateClip(t.Context(), "123")
	if err == nil {
		t.Fatal("CreateClip error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}

func TestHelixClipsClientSanitizesClipFields(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusOK, `{"data":[{"id":"\u001b[31mclip123\u202e","edit_url":"\u001b]0;x\u0007https://clips.twitch.tv/clip123/edit"}]}`))

	client := NewClipsClient(ClientConfig{Endpoint: server.URL})
	clip, err := client.CreateClip(t.Context(), "123")
	if err != nil {
		t.Fatalf("CreateClip error = %v", err)
	}
	want := broadcast.Clip{ID: "[31mclip123", EditURL: "]0;xhttps://clips.twitch.tv/clip123/edit"}
	if clip != want {
		t.Fatalf("clip = %#v, want %#v", clip, want)
	}
}
