package cli

import (
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/config"
)

func TestRefreshCapabilityWarning(t *testing.T) {

	for _, tt := range []struct {
		name string
		cfg  config.TwitchConfig
		want bool
	}{
		{
			// The setup `twi login` produces: refresh token and client ID
			// saved, no secret, so the refresh flow can never run.
			name: "refresh token without secret",
			cfg:  config.TwitchConfig{RefreshToken: "r", ClientID: "c"},
			want: true,
		},
		{
			name: "secret present",
			cfg:  config.TwitchConfig{RefreshToken: "r", ClientID: "c", ClientSecret: "s"},
			want: false,
		},
		{
			// Nothing to redeem, so nothing to warn about.
			name: "no refresh token",
			cfg:  config.TwitchConfig{ClientID: "c"},
			want: false,
		},
		{
			// Without a client ID the refresh flow is out of reach for a
			// second reason; the client id doctor check already covers it.
			name: "no client id",
			cfg:  config.TwitchConfig{RefreshToken: "r"},
			want: false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := refreshCapabilityWarning(tt.cfg)
			if (got != "") != tt.want {
				t.Fatalf("refreshCapabilityWarning = %q, want warning=%v", got, tt.want)
			}
			if tt.want && !strings.Contains(got, "4 hours") {
				t.Errorf("warning = %q, want it to name the expiry window", got)
			}
		})
	}
}

// TestRefreshCapabilityWarningKeepsSecretsOut guards the obvious hazard: this
// string is printed to a terminal that is often on stream.
func TestRefreshCapabilityWarningKeepsSecretsOut(t *testing.T) {
	got := refreshCapabilityWarning(config.TwitchConfig{
		RefreshToken: "super-secret-refresh",
		ClientID:     "client-id-value",
	})
	for _, secret := range []string{"super-secret-refresh", "client-id-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("warning leaked %q: %q", secret, got)
		}
	}
}

// TestHelixFactoriesReturnNilWithoutCredentials pins the contract the app
// relies on: with no Twitch API credentials, every Helix-backed adapter is a
// genuinely nil interface.
//
// This is easy to break. Returning a typed nil pointer instead -- say
// (*helix.ClipsClient)(nil) -- produces an interface that is not equal
// to nil, so every `if m.clipManager == nil` guard in the app would silently
// start passing and the feature would panic instead of staying switched off.
func TestHelixFactoriesReturnNilWithoutCredentials(t *testing.T) {
	var empty config.Config
	tokenSource := func() string { return "" }

	if got := newFollowedChannelLookup(empty, tokenSource); got != nil {
		t.Errorf("newFollowedChannelLookup = %#v, want a nil interface", got)
	}
	if got := newChannelManager(empty, tokenSource); got != nil {
		t.Errorf("newChannelManager = %#v, want a nil interface", got)
	}
	if got := newGameLookup(empty, tokenSource); got != nil {
		t.Errorf("newGameLookup = %#v, want a nil interface", got)
	}
	if got := newUserLookup(empty, tokenSource); got != nil {
		t.Errorf("newUserLookup = %#v, want a nil interface", got)
	}
	if got := newMarkerManager(empty, tokenSource); got != nil {
		t.Errorf("newMarkerManager = %#v, want a nil interface", got)
	}
	if got := newClipManager(empty, tokenSource); got != nil {
		t.Errorf("newClipManager = %#v, want a nil interface", got)
	}
	if got := newFollowerLookup(empty, tokenSource); got != nil {
		t.Errorf("newFollowerLookup = %#v, want a nil interface", got)
	}
	if got := newSubscriptionLookup(empty, tokenSource); got != nil {
		t.Errorf("newSubscriptionLookup = %#v, want a nil interface", got)
	}
	if got := newStreamStatusResolver(empty, tokenSource); got != nil {
		t.Errorf("newStreamStatusResolver = %#v, want a nil interface", got)
	}
	if got := newEmoteIndex(empty, tokenSource); got != nil {
		t.Errorf("newEmoteIndex = %#v, want nil", got)
	}
}

// TestHelixFactoriesBuildWithCredentials is the other half: with credentials
// present, each factory actually returns an adapter.
func TestHelixFactoriesBuildWithCredentials(t *testing.T) {
	var cfg config.Config
	cfg.Twitch.ClientID = "client-id"
	cfg.Twitch.OAuthToken = "oauth:token"
	tokenSource := func() string { return "oauth:token" }

	if got := newChannelManager(cfg, tokenSource); got == nil {
		t.Error("newChannelManager = nil, want an adapter")
	}
	if got := newClipManager(cfg, tokenSource); got == nil {
		t.Error("newClipManager = nil, want an adapter")
	}
	if got := newStreamStatusResolver(cfg, tokenSource); got == nil {
		t.Error("newStreamStatusResolver = nil, want an adapter")
	}
	if got := newEmoteIndex(cfg, tokenSource); got == nil {
		t.Error("newEmoteIndex = nil, want an emote index")
	}
}
