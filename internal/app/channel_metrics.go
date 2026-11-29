package app

import (
	"context"
	"log/slog"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
)

// channelMetricsPollInterval is longer than streamStatusPollInterval:
// follower/subscriber counts change far less often than LIVE status, and
// polling less often is kinder to Twitch's rate limits.
const channelMetricsPollInterval = 120 * time.Second

type channelMetricsTickMsg struct{}

type channelMetricsResolvedMsg struct {
	broadcasterID    string
	followers        broadcast.FollowersPage
	followersErr     error
	subscriptions    broadcast.SubscriptionsPage
	subscriptionsErr error
}

// scheduleChannelMetricsTick polls follower/subscriber counts on
// channelMetricsPollInterval. Disabled (both lookups nil) without live
// credentials or the relevant scopes.
func (m *shellModel) scheduleChannelMetricsTick() tea.Cmd {
	if (m.services.followerLookup == nil && m.services.subscriptionLookup == nil) || m.metrics.channelMetricsTickScheduled {
		return nil
	}
	m.metrics.channelMetricsTickScheduled = true
	return tea.Tick(channelMetricsPollInterval, func(time.Time) tea.Msg {
		return channelMetricsTickMsg{}
	})
}

func (m shellModel) resolveChannelMetricsCommand() tea.Cmd {
	if m.services.followerLookup == nil && m.services.subscriptionLookup == nil {
		return nil
	}
	followerLookup := m.services.followerLookup
	subscriptionLookup := m.services.subscriptionLookup
	userLookup := m.services.userLookup
	username := m.effectiveConfig.Twitch.Username
	knownID := m.selfBroadcasterID

	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()

		id, err := resolveBroadcasterID(ctx, userLookup, username, knownID)
		if err != nil {
			return channelMetricsResolvedMsg{followersErr: err, subscriptionsErr: err}
		}

		msg := channelMetricsResolvedMsg{broadcasterID: id}
		if followerLookup != nil {
			msg.followers, msg.followersErr = followerLookup.GetChannelFollowers(ctx, id, 25)
		}
		if subscriptionLookup != nil {
			msg.subscriptions, msg.subscriptionsErr = subscriptionLookup.GetBroadcasterSubscriptions(ctx, id, 1)
		}
		return msg
	}
}

func (m shellModel) applyChannelMetrics(msg channelMetricsResolvedMsg) shellModel {
	if msg.broadcasterID != "" {
		m.selfBroadcasterID = msg.broadcasterID
	}
	if m.services.followerLookup != nil && msg.followersErr != nil {
		m.debugChannelMetricsFailed("followers", msg.followersErr)
	}
	if m.services.followerLookup != nil && msg.followersErr == nil {
		m.metrics.followerCount = msg.followers.Total
		m.metrics.followerCountKnown = true
		m.applyNewFollowerActivity(msg.followers.Followers)
		// GetChannelFollowers only ever returns the logged-in user's own
		// followers, so the page can annotate a roster only while the active
		// channel is the user's own channel.
		if isOwnChannel(m.activeChannelName(), m.effectiveConfig.Twitch.Username) {
			m.activeChannelState().roster.applyFollowers(msg.followers.Followers)
		}
	}
	if m.services.subscriptionLookup != nil && msg.subscriptionsErr != nil {
		m.debugChannelMetricsFailed("subscriptions", msg.subscriptionsErr)
	}
	if m.services.subscriptionLookup != nil && msg.subscriptionsErr == nil {
		m.metrics.subscriberCount = msg.subscriptions.Total
		m.metrics.subscriberCountKnown = true
	}
	return m
}

// isOwnChannel reports whether channel belongs to the logged-in account
// username. Follower and subscriber metrics are polled for that account
// (resolveChannelMetricsCommand), so they describe only that channel.
func isOwnChannel(channel, username string) bool {
	own := twitch.ChannelKey(username)
	return own != "" && twitch.ChannelKey(channel) == own
}

func (m shellModel) debugChannelMetricsFailed(kind string, err error) {
	m.debugLogger.Log(context.Background(), "app.channel_metrics.poll_failed",
		slog.String("kind", kind),
		debuglog.Err("error", err),
	)
}

// channelMetricsState is the follower and subscriber counts shown in the
// status line, and the tick that refreshes them.
//
// The "known" flags exist because zero is a real count: a channel genuinely
// can have no subscribers, and that must read as "0" rather than as "not
// loaded yet", which is what a bare int cannot express.
type channelMetricsState struct {
	followerCount               int
	followerCountKnown          bool
	subscriberCount             int
	subscriberCountKnown        bool
	channelMetricsTickScheduled bool
}
