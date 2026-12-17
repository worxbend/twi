package bootstrap

import (
	"net/http"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// newLiveClientOptions builds the Helix-backed features against a live token
// source, so a mid-session refresh reaches them.
//
// Without it, every client froze the startup token at construction: after the
// IRC transport refreshed, chat kept working while the LIVE indicator,
// follower and subscriber counts, /clip, stream markers, Stream Info and the
// emote index all began returning 401 -- a failure mode that looks like
// several unrelated features breaking at once.
func newLiveClientOptions(cfg config.Config, holder *credentials.Holder) app.ClientOptions {
	tokenSource := holder.TokenSource()
	interactive := newRedirectSafeHTTPClient(helixInteractiveTimeout)
	background := newRedirectSafeHTTPClient(helixBackgroundTimeout)
	session := broadcast.NewSession(broadcast.Self{Login: cfg.Twitch.Username}, broadcast.Ports{
		Streams:          newStreamStatusResolver(cfg, tokenSource, interactive),
		Channels:         newChannelManager(cfg, tokenSource, background),
		Games:            newGameLookup(cfg, tokenSource, background),
		Users:            newUserLookup(cfg, tokenSource, interactive),
		Markers:          newMarkerManager(cfg, tokenSource, background),
		Followers:        newFollowerLookup(cfg, tokenSource, background),
		Subscriptions:    newSubscriptionLookup(cfg, tokenSource, background),
		Clips:            newClipManager(cfg, tokenSource, background),
		FollowedChannels: newFollowedChannelLookup(cfg, tokenSource, background),
	})
	return app.ClientOptions{EmoteIndex: newEmoteIndex(cfg, tokenSource, interactive), Broadcast: session}
}

func newRedirectSafeHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

const (
	// helixInteractiveTimeout bounds the Helix calls made while someone is
	// waiting on them -- emote search and the LIVE indicator -- where a slow
	// answer is worse than no answer.
	helixInteractiveTimeout = 2 * time.Second
	// helixBackgroundTimeout bounds the rest, which run behind the UI and
	// can afford to wait a little longer for a slow network.
	helixBackgroundTimeout = 5 * time.Second
)

// twitchAPIConfigured reports whether the credentials every Helix adapter
// needs are present.
//
// When they are not, the adapters are left nil and the features built on them
// stay quietly switched off, which is why every factory below checks this
// before constructing anything: twi is usable for reading chat with no Twitch
// API credentials at all, and it should not fill the screen with 401s to say
// so.
func twitchAPIConfigured(cfg config.Config) bool {
	return strings.TrimSpace(cfg.Twitch.ClientID) != "" &&
		cfg.Twitch.OAuthToken.Present()
}

// newHelixAdapter builds one Helix-backed adapter, or returns a nil T when
// Twitch API credentials are not configured.
//
// The factories below were the same three steps each -- check the
// credentials, fill in the same four settings, call the constructor -- so the
// steps live here and each factory now supplies only what differs: which
// constructor to call and how long to let its requests run.
//
// Returning T's zero value matters: T is an interface here (or, for the
// emote index, a pointer), and its zero value is nil. Returning a nil
// *HelixSomethingClient as an interface instead would produce a value that
// is non-nil but unusable, and every `if adapter == nil` guard in the app
// would stop working.
func newHelixAdapter[T any](cfg config.Config, tokenSource func() string, httpClient *http.Client, build func(helix.ClientConfig) T) T {
	var unavailable T
	if !twitchAPIConfigured(cfg) {
		return unavailable
	}
	return build(helix.ClientConfig{
		HTTPClient:       httpClient,
		ClientID:         cfg.Twitch.ClientID,
		OAuthToken:       cfg.Twitch.OAuthToken.Reveal(),
		OAuthTokenSource: tokenSource,
	})
}

// newFollowedChannelLookup wires the /channels picker's autocomplete to the
// user's real follow list, gated on Twitch API credentials
// (user:read:follows is requested at login but Twitch still enforces it
// per-request; tokens issued before that scope existed simply fall back to
// already-open and configured channels).
func newFollowedChannelLookup(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.FollowedChannelLookup {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.FollowedChannelLookup {
			return helix.NewFollowedChannelsClient(c)
		})
}

// newChannelManager wires the Stream Info tab's Get/Modify Channel
// Information calls to real Twitch Helix, gated only on Twitch API
// credentials (channel:manage:broadcast is requested at login but Twitch
// still enforces it per-request, so a missing grant simply surfaces as an
// API error on the tab rather than being pre-checked here).
func newChannelManager(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.ChannelManager {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.ChannelManager { return helix.NewChannelsClient(c) })
}

// newGameLookup resolves a Stream Info category name to its Twitch game ID
// when the user changes the category field.
func newGameLookup(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.GameLookup {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.GameLookup { return helix.NewGamesClient(c) })
}

// newUserLookup resolves Twitch user IDs by login: the logged-in user's own
// ID for Stream Info's Helix calls, and any active channel's broadcaster ID
// for channel-specific emote autocomplete.
func newUserLookup(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.UserLookup {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.UserLookup { return helix.NewUsersClient(c) })
}

// newMarkerManager wires the Misc tab's Create/Get Stream Marker calls to
// real Twitch Helix. Uses the same channel:manage:broadcast scope already
// requested for Stream Info, so no additional login scope is needed.
func newMarkerManager(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.MarkerManager {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.MarkerManager { return helix.NewMarkersClient(c) })
}

// newClipManager wires the /clip chat command's Create Clip calls to real
// Twitch Helix. Requires the clips:edit scope, requested at login alongside
// the other tab scopes; Twitch still enforces it per-request.
func newClipManager(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.ClipManager {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.ClipManager { return helix.NewClipsClient(c) })
}

// newFollowerLookup wires the status line's follower count to real Twitch
// Helix, gated on Twitch API credentials (moderator:read:followers is
// requested at login but Twitch still enforces it per-request).
func newFollowerLookup(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.FollowerLookup {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.FollowerLookup { return helix.NewFollowersClient(c) })
}

// newSubscriptionLookup wires the status line's subscriber count to real
// Twitch Helix, gated on Twitch API credentials (channel:read:subscriptions
// is requested at login but Twitch still enforces it per-request).
func newSubscriptionLookup(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.SubscriptionLookup {
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.SubscriptionLookup {
			return helix.NewSubscriptionsClient(c)
		})
}

// newEmoteIndex wires Ctrl+E emote search to real Twitch Helix emote data. EmoteIndex is in-memory only and needs no cache,
// just Client ID/OAuth token.
func newEmoteIndex(cfg config.Config, tokenSource func() string, httpClient *http.Client) *assets.EmoteIndex {
	if cfg.UI.EmoteAutocompleteMode.Off() {
		return nil
	}
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) *assets.EmoteIndex {
			return assets.NewEmoteIndex(helix.NewChatAssetsClient(helix.ChatAssetsClientConfig{ClientConfig: c}))
		})
}

// newStreamStatusResolver wires the real Twitch Helix "Get Streams" LIVE
// indicator, gated only on stream_status_mode and Twitch API credentials.
func newStreamStatusResolver(cfg config.Config, tokenSource func() string, httpClient *http.Client) broadcast.StreamLookup {
	if cfg.UI.StreamStatusMode.Off() {
		return nil
	}
	return newHelixAdapter(cfg, tokenSource, httpClient,
		func(c helix.ClientConfig) broadcast.StreamLookup { return helix.NewStreamsClient(c) })
}
