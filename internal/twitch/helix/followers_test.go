package helix

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

func TestHelixFollowersClientGetChannelFollowers(t *testing.T) {
	// moderator_id is the broadcaster itself.
	server := helixServer(t, wantRequest{query: url.Values{"broadcaster_id": {"123"}, "moderator_id": {"123"}, "first": {"20"}}},
		reply(http.StatusOK, `{"total":8,"data":[{"user_id":"11111","user_login":"user1","user_name":"User1","followed_at":"2026-07-14T22:22:08Z"}]}`))

	client := NewFollowersClient(ClientConfig{Endpoint: server.URL})
	page, err := client.GetChannelFollowers(t.Context(), "123", 0)
	if err != nil {
		t.Fatalf("GetChannelFollowers error = %v", err)
	}
	if page.Total != 8 {
		t.Fatalf("total = %d, want 8", page.Total)
	}
	want := broadcast.Follower{UserID: "11111", UserLogin: "user1", UserName: "User1", FollowedAt: time.Date(2026, 7, 14, 22, 22, 8, 0, time.UTC)}
	if len(page.Followers) != 1 || page.Followers[0] != want {
		t.Fatalf("followers = %#v, want [%#v]", page.Followers, want)
	}
}

func TestHelixFollowersClientMissingBroadcasterID(t *testing.T) {
	client := NewFollowersClient(ClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.GetChannelFollowers(t.Context(), "  ", 20); err == nil {
		t.Fatal("GetChannelFollowers error = nil, want missing broadcaster ID error")
	}
}

func TestHelixFollowersClientMissingScopeIsDetectable(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusUnauthorized, `{"error":"Unauthorized","status":401,"message":"Missing scope: moderator:read:followers"}`))

	client := NewFollowersClient(ClientConfig{Endpoint: server.URL})
	_, err := client.GetChannelFollowers(t.Context(), "123", 20)
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}
}

func TestHelixFollowersClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusForbidden, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewFollowersClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
	_, err := client.GetChannelFollowers(t.Context(), "123", 20)
	if err == nil {
		t.Fatal("GetChannelFollowers error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}

func TestHelixFollowersClientSanitizesDisplayFields(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusOK, `{"total":1,"data":[{"user_id":"11111","user_login":"\u001b[31m\u001b]0;u\u0007user1\u202e","user_name":"\u001b[2JUser1\u202e","followed_at":"2026-07-14T22:22:08Z"}]}`))

	client := NewFollowersClient(ClientConfig{Endpoint: server.URL})
	page, err := client.GetChannelFollowers(t.Context(), "123", 20)
	if err != nil {
		t.Fatalf("GetChannelFollowers error = %v", err)
	}
	if len(page.Followers) != 1 {
		t.Fatalf("followers = %#v, want 1 entry", page.Followers)
	}
	got := page.Followers[0]
	if got.UserLogin != "[31m]0;uuser1" || got.UserName != "[2JUser1" {
		t.Fatalf("follower = %#v, want sanitized login and name", got)
	}
	if textsafe.NeedsSanitizing(got.UserLogin) || textsafe.NeedsSanitizing(got.UserName) {
		t.Fatalf("follower %#v is not display-safe", got)
	}
}
