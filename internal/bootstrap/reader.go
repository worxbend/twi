package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventsub"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// eventSubFactory returns the reader factory for an EventSub data reader on
// channels. Each call resolves the channels and the moderator rooms through
// Helix before it opens the EventSub client.
func (w wiring) eventSubFactory(cfg config.Config, manager *runtimeauth.Manager, channels []string, allowPartial bool, connectTimeout time.Duration) func(context.Context) (chatservice.Reader, error) {
	helixConfig := helix.ClientConfig{
		ClientID:         cfg.Twitch.ClientID,
		Endpoint:         w.endpoints.helix,
		OAuthTokenSource: manager.Token,
		RequestTimeout:   connectTimeout,
	}
	lookup := helix.NewUsersClient(helixConfig)
	roles := helix.NewModeratedChannelsClient(helixConfig)
	subscriber := eventSubSubscriber{helix.NewEventSubSubscriptionsClient(helixConfig)}
	return func(ctx context.Context) (chatservice.Reader, error) {
		users, err := lookup.GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: channels})
		if err != nil {
			return nil, classifyHelixAuthError(err)
		}
		resolved, excluded, err := resolveEventSubChannels(channels, users, allowPartial)
		if err != nil {
			return nil, err
		}
		moderated, err := resolveModeratorChannels(ctx, roles, manager.Identity(), manager.Scopes(), resolved)
		if err != nil {
			return nil, classifyHelixAuthError(err)
		}
		client, err := eventsub.NewClient(eventsub.Config{
			ModeratorChannels: moderated,
			Scopes:            manager.Scopes(),
			ConnectTimeout:    connectTimeout,
			AccountLogin:      manager.Identity().Login,
			UserID:            manager.Identity().UserID,
			Subscriber:        subscriber,
			Channels:          resolved,
			ExcludedChannels:  excluded,
			Quota:             w.quota,
		})
		if err != nil {
			return nil, err
		}
		return client, nil
	}
}

// classifyHelixAuthError joins twitch.ErrAuthFailed onto Helix 401/403 and
// missing-scope rejections while keeping any *helix.HTTPError reachable via
// errors.AsType.
func classifyHelixAuthError(err error) error {
	if err == nil || errors.Is(err, twitch.ErrAuthFailed) {
		return err
	}
	if broadcast.IsMissingScope(err) {
		return errors.Join(err, twitch.ErrAuthFailed)
	}
	if httpErr, ok := errors.AsType[*helix.HTTPError](err); ok && (httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden) {
		return errors.Join(err, twitch.ErrAuthFailed)
	}
	return err
}

// eventSubSubscriber adapts the Helix subscriptions client to the eventsub
// port; the two adapters never import each other (ADR 0011).
type eventSubSubscriber struct {
	client *helix.EventSubSubscriptionsClient
}

func (s eventSubSubscriber) Create(ctx context.Context, sub eventsub.Subscription) (eventsub.Cost, error) {
	cost, err := s.client.Create(ctx, helix.EventSubSubscription(sub))
	return eventsub.Cost(cost), err
}

func resolveEventSubChannels(channels []string, users []broadcast.UserIdentity, partial bool) ([]eventsub.Channel, []string, error) {
	byLogin := make(map[string]string, len(users))
	for _, user := range users {
		byLogin[twitch.ChannelKey(user.Login)] = user.UserID
	}
	resolved := make([]eventsub.Channel, 0, len(channels))
	var excluded []string
	for _, channel := range channels {
		id := byLogin[twitch.ChannelKey(channel)]
		if id == "" {
			if !partial {
				return nil, nil, fmt.Errorf("channel_resolution_failed: %s", channel)
			}
			excluded = append(excluded, channel)
			continue
		}
		resolved = append(resolved, eventsub.Channel{Login: channel, ID: id})
	}
	if len(resolved) == 0 {
		return nil, nil, fmt.Errorf("channel_resolution_failed: no available selected channels")
	}
	return resolved, excluded, nil
}

// resolveModeratorChannels treats Twitch's current role list as the authority.
// Scope grants permit lookup/subscription; they never establish a room role.
func resolveModeratorChannels(ctx context.Context, lookup broadcast.ModeratedChannelLookup, identity auth.TokenIdentity, scopes []auth.Scope, channels []eventsub.Channel) ([]string, error) {
	if !eventsub.CanReadModeration(scopes) || !slices.Contains(scopes, auth.ScopeUserReadModeratedChannels) {
		return nil, nil
	}
	selected := []string{}
	wanted := map[string]bool{}
	for _, channel := range channels {
		if channel.ID != identity.UserID && !wanted[channel.ID] {
			wanted[channel.ID] = true
			selected = append(selected, channel.ID)
		}
	}
	if len(selected) == 0 {
		return nil, nil
	}
	proof, err := lookup.GetModeratedChannels(ctx, identity.UserID, selected)
	if err != nil {
		return nil, err
	}
	result := []string{}
	seen := map[string]bool{}
	for _, channel := range proof {
		if wanted[channel.BroadcasterID] && !seen[channel.BroadcasterID] {
			seen[channel.BroadcasterID] = true
			result = append(result, channel.BroadcasterID)
		}
	}
	return result, nil
}

// newDataReader builds the reader req selects over cfg's credentials.
func (w wiring) newDataReader(cfg config.Config, credentialStatus credentials.Resolution, req cli.ReaderRequest) (*chatservice.Service, error) {
	manager := w.readerAuth(cfg, credentialStatus, req)
	factory := func(context.Context) (chatservice.Reader, error) {
		ircCfg := headlessIRCConfig(manager, req.Channels)
		ircCfg.Quota = w.quota
		client, err := irc.NewClient(ircCfg)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
	if req.Transport == automation.TransportEventSub {
		factory = w.eventSubFactory(cfg, manager, req.Channels, req.AllowPartial, req.ConnectTimeout)
	}
	readerFactory := factory
	factory = func(ctx context.Context) (chatservice.Reader, error) {
		err := manager.ValidateIfDue(ctx)
		var reader chatservice.Reader
		if err == nil {
			reader, err = readerFactory(ctx)
		}
		if err != nil {
			req.Logger.Log(ctx, "chat.reader.connect.failed", slog.String("transport", string(req.Transport)), debuglog.Err("error", err))
		}
		return reader, err
	}
	selected, err := twitch.ParseChannels(req.Channels)
	if err != nil {
		return nil, err
	}
	return chatservice.New(chatservice.Config{Identity: manager.Identity, AllowPartial: req.AllowPartial, Factory: factory, Channels: selected, ConnectTimeout: req.ConnectTimeout, Validate: manager.Validate, MaxReconnects: readerReconnects(req)})
}

// readerAuth is the token manager of the reader req selects. req.Secrets,
// when set, learns every token the manager can install before it installs
// it, as the live chat's manager's sink does: a refresh grant's tokens and
// the saved tokens another process wrote. A reader opened with req.Session
// uses the manager its chat's first reader built there.
func (w wiring) readerAuth(cfg config.Config, credentialStatus credentials.Resolution, req cli.ReaderRequest) *runtimeauth.Manager {
	required := []auth.Scope{auth.ScopeChatRead}
	if req.Transport == automation.TransportEventSub {
		required = []auth.Scope{auth.ScopeUserReadChat}
	}
	build := func() *runtimeauth.Manager { return w.newTokenManager(cfg, credentialStatus, req.Secrets, required...) }
	if req.Session != nil {
		return req.Session.Manager(build)
	}
	return build()
}

// readerReconnects is the reconnect budget of the reader req selects. An
// interactive reader, the TUI's, retries until the user quits, so a network
// outage does not end chat (ADR 0010). A headless one keeps chatservice's
// default of five attempts, which an outage of about 8 s uses up: consume and
// record then exit 4, and their supervisor restarts them (docs/operations.md).
func readerReconnects(req cli.ReaderRequest) int {
	if req.Interactive {
		return math.MaxInt
	}
	return 0
}

func headlessIRCConfig(manager *runtimeauth.Manager, channels []string) irc.Config {
	creds := manager.Credentials()
	ircCfg := irc.Config{Username: manager.Identity().Login, OAuthToken: manager.Token(), Secrets: ircSecrets(creds), Channels: channels}
	if creds.RefreshAvailable() {
		ircCfg.RefreshOAuth = newIRCRefreshHook(manager, nil)
	}
	return ircCfg
}
