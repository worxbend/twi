package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// liveIRCTransportFactory builds a transport from whatever credentials are
// current, not from the ones present at startup.
//
// The factory is called again for every manual reconnect, and a refresh in
// between rotates both tokens. Reading through the holder is what makes ctrl+r
// work after a refresh; capturing cfg by value is what made it rebuild the
// client with credentials Twitch had already invalidated.
func liveIRCTransportFactory(cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus) app.ChatTransportFactory {
	return func(context.Context) (twitch.ChatClient, error) {
		return irc.NewClient(liveIRCConfig(cfg, holder, logger, credentialStatus))
	}
}

// liveIRCConfig assembles the transport config from the credentials that are
// current right now, which is the whole point of the holder.
func liveIRCConfig(cfg config.Config, holder *credentialHolder, logger debuglog.Logger, credentialStatus credentialLoadStatus) irc.Config {
	creds := tokenCredentials(holder.current())
	refresh, sharedCallback, validate := sharedIRCRefresh(cfg, holder, credentialStatus)
	ircCfg := irc.Config{
		ValidateOAuth:  validate,
		Username:       creds.Username,
		OAuthToken:     creds.OAuthToken,
		Secrets:        ircSecrets(creds),
		Channels:       cfg.DefaultChannels,
		DebugLogger:    logger,
		OnOAuthRefresh: sharedCallback,
	}
	if creds.RefreshAvailable() {
		ircCfg.RefreshOAuth = refresh
	}
	return ircCfg
}

// newLiveClientOptionsWithHolder builds the Helix-backed features against a
// live token source, so a mid-session refresh reaches them.
//
// Without it, every client froze the startup token at construction: after the
// IRC transport refreshed, chat kept working while the LIVE indicator,
// follower and subscriber counts, /clip, stream markers, Stream Info and the
// emote index all began returning 401 -- a failure mode that looks like
// several unrelated features breaking at once.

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
		strings.TrimSpace(cfg.Twitch.OAuthToken) != ""
}

// newHelixAdapter builds one Helix-backed adapter, or returns a nil T when
// Twitch API credentials are not configured.
//
// The eight factories below were the same three steps each -- check the
// credentials, fill in the same four settings, call the constructor -- so the
// steps live here and each factory now supplies only what differs: which
// constructor to call and how long to let its requests run.
//
// Returning T's zero value matters: T is always an interface here, and its
// zero value is a nil interface. Returning a nil *HelixSomethingClient
// instead would produce an interface that is non-nil but unusable, and every
// `if adapter == nil` guard in the app would stop working.
func newHelixAdapter[T any](cfg config.Config, tokenSource func() string, timeout time.Duration, build func(helix.ClientConfig) T) T {
	var unavailable T
	if !twitchAPIConfigured(cfg) {
		return unavailable
	}
	return build(helix.ClientConfig{
		HTTPClient:       &http.Client{Timeout: timeout},
		ClientID:         cfg.Twitch.ClientID,
		OAuthToken:       cfg.Twitch.OAuthToken,
		OAuthTokenSource: tokenSource,
	})
}

// newFollowedChannelLookup wires the /channels picker's autocomplete to the
// user's real follow list, gated on Twitch API credentials
// (user:read:follows is requested at login but Twitch still enforces it
// per-request; tokens issued before that scope existed simply fall back to
// already-open and configured channels).
func newFollowedChannelLookup(cfg config.Config, tokenSource func() string) twitch.FollowedChannelLookup {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.FollowedChannelLookup {
			return helix.NewFollowedChannelsClient(c)
		})
}

// newChannelManager wires the Stream Info tab's Get/Modify Channel
// Information calls to real Twitch Helix, gated only on Twitch API
// credentials (channel:manage:broadcast is requested at login but Twitch
// still enforces it per-request, so a missing grant simply surfaces as an
// API error on the tab rather than being pre-checked here).
func newChannelManager(cfg config.Config, tokenSource func() string) twitch.ChannelManager {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.ChannelManager { return helix.NewChannelsClient(c) })
}

// newGameLookup resolves a Stream Info category name to its Twitch game ID
// when the user changes the category field.
func newGameLookup(cfg config.Config, tokenSource func() string) twitch.GameLookup {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.GameLookup { return helix.NewGamesClient(c) })
}

// newUserLookup resolves Twitch user IDs by login: the logged-in user's own
// ID for Stream Info's Helix calls, and any active channel's broadcaster ID
// for channel-specific emote autocomplete.
func newUserLookup(cfg config.Config, tokenSource func() string) twitch.UserLookup {
	return newHelixAdapter(cfg, tokenSource, helixInteractiveTimeout,
		func(c helix.ClientConfig) twitch.UserLookup { return helix.NewUsersClient(c) })
}

// newMarkerManager wires the Misc tab's Create/Get Stream Marker calls to
// real Twitch Helix. Uses the same channel:manage:broadcast scope already
// requested for Stream Info, so no additional login scope is needed.
func newMarkerManager(cfg config.Config, tokenSource func() string) twitch.MarkerManager {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.MarkerManager { return helix.NewMarkersClient(c) })
}

// newClipManager wires the /clip chat command's Create Clip calls to real
// Twitch Helix. Requires the clips:edit scope, requested at login alongside
// the other tab scopes; Twitch still enforces it per-request.
func newClipManager(cfg config.Config, tokenSource func() string) twitch.ClipManager {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.ClipManager { return helix.NewClipsClient(c) })
}

// newFollowerLookup wires the status line's follower count to real Twitch
// Helix, gated on Twitch API credentials (moderator:read:followers is
// requested at login but Twitch still enforces it per-request).
func newFollowerLookup(cfg config.Config, tokenSource func() string) twitch.FollowerLookup {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.FollowerLookup { return helix.NewFollowersClient(c) })
}

// newSubscriptionLookup wires the status line's subscriber count to real
// Twitch Helix, gated on Twitch API credentials (channel:read:subscriptions
// is requested at login but Twitch still enforces it per-request).
func newSubscriptionLookup(cfg config.Config, tokenSource func() string) twitch.SubscriptionLookup {
	return newHelixAdapter(cfg, tokenSource, helixBackgroundTimeout,
		func(c helix.ClientConfig) twitch.SubscriptionLookup {
			return helix.NewSubscriptionsClient(c)
		})
}

// newEmoteIndex wires Ctrl+E emote search to real Twitch Helix emote data. EmoteIndex is in-memory only and needs no cache,
// just Client ID/OAuth token.
func newEmoteIndex(cfg config.Config, tokenSource func() string) *assets.EmoteIndex {
	if strings.EqualFold(strings.TrimSpace(cfg.Features.EmoteAutocompleteMode), "off") {
		return nil
	}
	if !twitchAPIConfigured(cfg) {
		return nil
	}
	return assets.NewEmoteIndex(helix.NewChatAssetsClient(helix.ChatAssetsClientConfig{
		HTTPClient:       &http.Client{Timeout: helixInteractiveTimeout},
		ClientID:         cfg.Twitch.ClientID,
		OAuthToken:       cfg.Twitch.OAuthToken,
		OAuthTokenSource: tokenSource,
	}))
}

// newStreamStatusResolver wires the real Twitch Helix "Get Streams" LIVE
// indicator, gated only on stream_status_mode and Twitch API credentials.
func newStreamStatusResolver(cfg config.Config, tokenSource func() string) twitch.StreamLookup {
	if strings.EqualFold(strings.TrimSpace(cfg.Features.StreamStatusMode), "off") {
		return nil
	}
	return newHelixAdapter(cfg, tokenSource, helixInteractiveTimeout,
		func(c helix.ClientConfig) twitch.StreamLookup { return helix.NewStreamsClient(c) })
}

func (r *runner) runHistoryChat(ctx context.Context, cfg config.Config, path string, stdout, stderr io.Writer, allowSend ...bool) int {
	source, err := app.NewHistoryChatSource(ctx, path, cfg.DefaultChannels, cfg.Features.ScrollbackLimit)
	if err != nil {
		fmt.Fprintf(stderr, "history attachment: %s\n", config.RedactDisplayValue(err.Error()))
		return 7
	}
	defer source.Close()
	var display app.ChatSource = source
	if len(allowSend) > 0 && allowSend[0] {
		sender, err := r.newStoredAcknowledgedSender(ctx, cfg)
		if err != nil {
			fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
			return producerAuthErrorCode(err)
		}
		display = &historySendingSource{HistoryChatSource: source, acknowledgedSender: sender}
		cfg.Twitch.Username = sender.delivery.Identity().Login
	}
	if err := r.runLiveChat(stdout, cfg, display, app.ClientOptions{Context: ctx, SourceDetail: "local history"}); err != nil {
		fmt.Fprintf(stderr, "history chat: %s\n", config.RedactDisplayValue(err.Error()))
		return 7
	}
	return 0
}

func (r *runner) runServiceChat(ctx context.Context, cfg config.Config, opts chatOptions, stdout, stderr io.Writer) (result int) {
	var recorder *history.Attachment
	if opts.recordHistory != "" {
		var err error
		recorder, err = history.OpenAttachment(ctx, opts.recordHistory, channelKeys(cfg.DefaultChannels), opts.transport)
		if err != nil {
			fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
			return 7
		}
		defer func() {
			if err := recorder.Close(); err != nil {
				fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
				result = 7
			}
		}()
	}
	var capture app.ChatRecorder
	if recorder != nil {
		capture = recorder
	}
	source, err := app.NewServiceChatSource(ctx, func(parent context.Context) (*chatservice.Service, error) {
		return r.makeDataReader(parent, dataOptions{account: opts.account, channels: stringList(cfg.DefaultChannels), configPath: opts.configPath, connectTimeout: 30 * time.Second}, opts.transport)
	}, opts.transport, capture)
	if err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return dataErrorCode(err)
	}
	defer source.Close()
	if login := source.Identity().Login; login != "" {
		cfg.Twitch.Username = login
	}
	var display app.ChatSource = source
	if opts.allowSend {
		sender, err := r.newStoredAcknowledgedSender(ctx, cfg)
		if err != nil {
			fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
			return producerAuthErrorCode(err)
		}
		display = &serviceSendingSource{ServiceChatSource: source, acknowledgedSender: sender}
	}
	if err := r.runLiveChat(stdout, cfg, display, app.ClientOptions{Context: ctx, Recorder: capture, SourceDetail: "Twitch " + opts.transport}); err != nil {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return 7
	}
	return 0
}
