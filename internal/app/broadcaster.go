package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
)

// resolveSelfBroadcasterID looks up the logged-in user's own Twitch user ID
// by login, the broadcaster_id every Stream Info and Misc tab Helix call
// needs. Shared so both tabs reuse one lookup instead of resolving (and
// caching, via shellModel.selfBroadcasterID) the ID twice.
func resolveSelfBroadcasterID(ctx context.Context, userLookup broadcast.UserLookup, username string) (string, error) {
	username = strings.TrimSpace(username)
	if userLookup == nil || username == "" {
		return "", errors.New("resolve your Twitch user ID: missing username or user lookup")
	}
	users, err := userLookup.GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: []string{username}})
	if err != nil {
		return "", err
	}
	for _, u := range users {
		if strings.EqualFold(u.Login, username) {
			return u.UserID, nil
		}
	}
	return "", fmt.Errorf("could not resolve a Twitch user ID for %q", username)
}

// resolveBroadcasterID returns knownID as-is when it's already set, and
// otherwise resolves it via resolveSelfBroadcasterID. Callers use this to
// avoid repeating the "use the cached ID or look it up" check at every Helix
// call site.
func resolveBroadcasterID(ctx context.Context, userLookup broadcast.UserLookup, username, knownID string) (string, error) {
	if knownID != "" {
		return knownID, nil
	}
	return resolveSelfBroadcasterID(ctx, userLookup, username)
}

// newBroadcastSession builds the broadcast session from the per-port client
// options while the features move onto it one at a time (T-120).
func newBroadcastSession(cfg config.Config, opts ClientOptions) *broadcast.Session {
	return broadcast.NewSession(broadcast.Self{Login: cfg.Twitch.Username}, broadcast.Ports{
		Streams:          opts.StreamStatusResolver,
		Channels:         opts.ChannelManager,
		Games:            opts.GameLookup,
		Users:            opts.UserLookup,
		Markers:          opts.MarkerManager,
		Clips:            opts.ClipManager,
		Followers:        opts.FollowerLookup,
		Subscriptions:    opts.SubscriptionLookup,
		FollowedChannels: opts.FollowedChannels,
	})
}

// helixCommand runs call against session in a Bubble Tea command, bounded by
// the shell's lifetime and twitchRequestTimeout, and delivers the message
// call returns. It is a function, not a shellModel method, to keep that
// type's method count down (budget).
func helixCommand(lifetime context.Context, session *broadcast.Session, call func(context.Context, *broadcast.Session) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()
		return call(ctx, session)
	}
}
