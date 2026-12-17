package bootstrap

import (
	"net/http"
	"testing"

	"github.com/worxbend/twi/internal/config"
)

// TestHelixFactoriesReturnNilWithoutCredentials pins the contract the app
// relies on: with no Twitch API credentials, every Helix-backed adapter is a
// genuinely nil interface.
//
// This is easy to break. Returning a typed nil pointer instead -- say
// (*helix.ClipsClient)(nil) -- produces an interface that is not equal
// to nil, so broadcast.Session.Has would report the feature wired and the
// feature would panic instead of staying switched off.
func TestHelixFactoriesReturnNilWithoutCredentials(t *testing.T) {
	t.Parallel()
	var empty config.Config
	tokenSource := func() string { return "" }
	interactive := newRedirectSafeHTTPClient(helixInteractiveTimeout)
	background := newRedirectSafeHTTPClient(helixBackgroundTimeout)

	if got := newFollowedChannelLookup(empty, tokenSource, background); got != nil {
		t.Errorf("newFollowedChannelLookup = %#v, want a nil interface", got)
	}
	if got := newChannelManager(empty, tokenSource, background); got != nil {
		t.Errorf("newChannelManager = %#v, want a nil interface", got)
	}
	if got := newGameLookup(empty, tokenSource, background); got != nil {
		t.Errorf("newGameLookup = %#v, want a nil interface", got)
	}
	if got := newUserLookup(empty, tokenSource, interactive); got != nil {
		t.Errorf("newUserLookup = %#v, want a nil interface", got)
	}
	if got := newMarkerManager(empty, tokenSource, background); got != nil {
		t.Errorf("newMarkerManager = %#v, want a nil interface", got)
	}
	if got := newClipManager(empty, tokenSource, background); got != nil {
		t.Errorf("newClipManager = %#v, want a nil interface", got)
	}
	if got := newFollowerLookup(empty, tokenSource, background); got != nil {
		t.Errorf("newFollowerLookup = %#v, want a nil interface", got)
	}
	if got := newSubscriptionLookup(empty, tokenSource, background); got != nil {
		t.Errorf("newSubscriptionLookup = %#v, want a nil interface", got)
	}
	if got := newStreamStatusResolver(empty, tokenSource, interactive); got != nil {
		t.Errorf("newStreamStatusResolver = %#v, want a nil interface", got)
	}
	if got := newEmoteIndex(empty, tokenSource, interactive); got != nil {
		t.Errorf("newEmoteIndex = %#v, want nil", got)
	}
}

// TestHelixFactoriesBuildWithCredentials is the other half: with credentials
// present, each factory actually returns an adapter.
func TestHelixFactoriesBuildWithCredentials(t *testing.T) {
	t.Parallel()
	var cfg config.Config
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.OAuthToken = "oauth:token"
	tokenSource := func() string { return "oauth:token" }
	interactive := newRedirectSafeHTTPClient(helixInteractiveTimeout)
	background := newRedirectSafeHTTPClient(helixBackgroundTimeout)

	if got := newChannelManager(cfg, tokenSource, background); got == nil {
		t.Error("newChannelManager = nil, want an adapter")
	}
	if got := newClipManager(cfg, tokenSource, background); got == nil {
		t.Error("newClipManager = nil, want an adapter")
	}
	if got := newStreamStatusResolver(cfg, tokenSource, interactive); got == nil {
		t.Error("newStreamStatusResolver = nil, want an adapter")
	}
	if got := newEmoteIndex(cfg, tokenSource, interactive); got == nil {
		t.Error("newEmoteIndex = nil, want an emote index")
	}
}

func TestRedirectSafeHTTPClientRefusesRedirects(t *testing.T) {
	t.Parallel()
	client := newRedirectSafeHTTPClient(helixInteractiveTimeout)
	if client.Timeout != helixInteractiveTimeout {
		t.Fatalf("Timeout = %v, want %v", client.Timeout, helixInteractiveTimeout)
	}
	if client.CheckRedirect == nil {
		t.Fatal("CheckRedirect is nil, want redirect refusal")
	}
	if err := client.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("CheckRedirect = %v, want http.ErrUseLastResponse", err)
	}
}
