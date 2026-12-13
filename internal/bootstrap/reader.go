package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventsub"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

func (w wiring) eventSubFactory(cfg config.Config, manager *runtimeauth.Manager, channels []string, allowPartial bool, connectTimeout time.Duration) (func(context.Context) (chatservice.Reader, error), error) {
	helixConfig := helix.ClientConfig{ClientID: cfg.Twitch.ClientID, OAuthTokenSource: manager.Token}
	lookup := helix.NewUsersClient(helixConfig)
	return func(ctx context.Context) (chatservice.Reader, error) {
		users, err := lookup.GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: channels})
		if err != nil {
			return nil, err
		}
		resolved, excluded, err := resolveEventSubChannels(channels, users, allowPartial)
		if err != nil {
			return nil, err
		}
		roles := helix.NewModeratedChannelsClient(helixConfig)
		moderated, err := resolveModeratorChannels(ctx, roles, manager.Identity(), manager.Scopes(), resolved)
		if err != nil {
			return nil, err
		}
		client, err := eventsub.NewClient(eventsub.Config{ModeratorChannels: moderated, Scopes: manager.Scopes(), ConnectTimeout: connectTimeout, AccountLogin: manager.Identity().Login, UserID: manager.Identity().UserID, Subscriber: eventSubSubscriber{helix.NewEventSubSubscriptionsClient(helixConfig)}, Channels: resolved, ExcludedChannels: excluded, Quota: w.quota})
		if err != nil {
			return nil, err
		}
		return client, nil
	}, nil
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
	required := []auth.Scope{auth.ScopeChatRead}
	if req.Transport == automation.TransportEventSub {
		required = []auth.Scope{auth.ScopeUserReadChat}
	}
	manager := runtimeauth.New(w.newRuntimeAuthConfig(cfg.Twitch.TokenCredentials(), cfg, credentialStatus, required...))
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
		var err error
		factory, err = w.eventSubFactory(cfg, manager, req.Channels, req.AllowPartial, req.ConnectTimeout)
		if err != nil {
			return nil, err
		}
	}
	readerFactory := factory
	factory = func(ctx context.Context) (chatservice.Reader, error) {
		if err := manager.ValidateIfDue(ctx); err != nil {
			return nil, err
		}
		return readerFactory(ctx)
	}
	selected, err := twitch.ParseChannels(req.Channels)
	if err != nil {
		return nil, err
	}
	return chatservice.New(chatservice.Config{Identity: manager.Identity, AllowPartial: req.AllowPartial, Factory: factory, Channels: selected, ConnectTimeout: req.ConnectTimeout, Validate: manager.Validate})
}

func headlessIRCConfig(manager *runtimeauth.Manager, channels []string) irc.Config {
	credentials := manager.Credentials()
	ircCfg := irc.Config{Username: manager.Identity().Login, OAuthToken: manager.Token(), Secrets: ircSecrets(credentials), Channels: channels}
	if credentials.RefreshAvailable() {
		ircCfg.RefreshOAuth = func(ctx context.Context, at time.Time) (auth.RefreshResult, error) {
			if err := manager.Refresh(ctx); err != nil {
				return auth.RefreshResult{}, err
			}
			refreshed := manager.Credentials()
			return auth.RefreshResult{AccessToken: secret.NewSecret(twitch.NormalizeIRCOAuthToken(refreshed.OAuthToken.Reveal())), RefreshToken: refreshed.RefreshToken, RefreshedAt: at, RefreshTokenUpdated: refreshed.RefreshToken != credentials.RefreshToken}, nil
		}
	}
	return ircCfg
}
