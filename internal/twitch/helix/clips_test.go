package helix

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
)

func TestHelixClipsClientCreateClip(t *testing.T) {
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
		fmt.Fprint(w, `{"data":[{"id":"clip123","edit_url":"https://clips.twitch.tv/clip123/edit"}]}`)
	}))
	defer server.Close()

	client := NewClipsClient(ClipsClientConfig{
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
	client := NewClipsClient(ClipsClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.CreateClip(t.Context(), "  "); err == nil {
		t.Fatal("CreateClip error = nil, want missing broadcaster ID error")
	}
}

func TestHelixClipsClientMissingScopeIsDetectable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized","status":401,"message":"Missing scope: clips:edit"}`)
	}))
	defer server.Close()

	client := NewClipsClient(ClipsClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
	_, err := client.CreateClip(t.Context(), "123")
	if err == nil {
		t.Fatal("CreateClip error = nil, want 401 error")
	}
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}
}

func TestHelixClipsClientNotLiveIsDetectable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Not Found","status":404,"message":"broadcaster not streaming"}`)
	}))
	defer server.Close()

	client := NewClipsClient(ClipsClientConfig{Endpoint: server.URL})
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "server saw oauth:access-token and Bearer bearer-secret")
	}))
	defer server.Close()

	client := NewClipsClient(ClipsClientConfig{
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"\u001b[31mclip123\u202e","edit_url":"\u001b]0;x\u0007https://clips.twitch.tv/clip123/edit"}]}`)
	}))
	defer server.Close()

	client := NewClipsClient(ClipsClientConfig{Endpoint: server.URL})
	clip, err := client.CreateClip(t.Context(), "123")
	if err != nil {
		t.Fatalf("CreateClip error = %v", err)
	}
	want := broadcast.Clip{ID: "[31mclip123", EditURL: "]0;xhttps://clips.twitch.tv/clip123/edit"}
	if clip != want {
		t.Fatalf("clip = %#v, want %#v", clip, want)
	}
}
