package helix

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
)

func TestHelixSubscriptionsClientGetBroadcasterSubscriptions(t *testing.T) {
	server := helixServer(t, wantRequest{query: url.Values{"broadcaster_id": {"123"}, "first": {"1"}}},
		reply(http.StatusOK, `{"data":[],"pagination":{},"total":12,"points":13}`))

	client := NewSubscriptionsClient(ClientConfig{Endpoint: server.URL})
	page, err := client.GetBroadcasterSubscriptions(t.Context(), "123", 0)
	if err != nil {
		t.Fatalf("GetBroadcasterSubscriptions error = %v", err)
	}
	if page.Total != 12 || page.Points != 13 {
		t.Fatalf("page = %#v, want total=12 points=13", page)
	}
}

func TestHelixSubscriptionsClientMissingBroadcasterID(t *testing.T) {
	client := NewSubscriptionsClient(ClientConfig{Endpoint: "http://unused.invalid"})
	if _, err := client.GetBroadcasterSubscriptions(t.Context(), "  ", 1); err == nil {
		t.Fatal("GetBroadcasterSubscriptions error = nil, want missing broadcaster ID error")
	}
}

func TestHelixSubscriptionsClientMissingScopeIsDetectable(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusUnauthorized, `{"error":"Unauthorized","status":401,"message":"Missing scope: channel:read:subscriptions"}`))

	client := NewSubscriptionsClient(ClientConfig{Endpoint: server.URL})
	_, err := client.GetBroadcasterSubscriptions(t.Context(), "123", 1)
	if !broadcast.IsMissingScope(err) {
		t.Fatalf("IsMissingScope(%v) = false, want true", err)
	}
}

func TestHelixSubscriptionsClientAPIErrorsAreCredentialSafe(t *testing.T) {
	server := helixServer(t, wantRequest{}, reply(http.StatusForbidden, "server saw oauth:access-token and Bearer bearer-secret"))

	client := NewSubscriptionsClient(ClientConfig{Endpoint: server.URL, OAuthToken: "oauth:access-token"})
	_, err := client.GetBroadcasterSubscriptions(t.Context(), "123", 1)
	if err == nil {
		t.Fatal("GetBroadcasterSubscriptions error = nil, want API error")
	}
	assertTokenValidatorErrorDoesNotLeak(t, err, "oauth:access-token", "access-token", "Bearer bearer-secret", "bearer-secret")
}
