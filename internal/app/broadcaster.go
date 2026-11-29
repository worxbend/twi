package app

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
)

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
