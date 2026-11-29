package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestChannelMetricsResolvesFollowerAndSubscriberCounts(t *testing.T) {
	model := newMockModel("example", configLoggedInAs("example"))
	useBroadcast(&model, "123", broadcast.Ports{
		Followers: &appFakeFollowerLookup{page: broadcast.FollowersPage{Total: 42, Followers: []broadcast.Follower{
			{UserID: "1", UserName: "Viewer1"},
		}}},
		Subscriptions: &appFakeSubscriptionLookup{page: broadcast.SubscriptionsPage{Total: 7, Points: 9}},
	})

	cmd := model.resolveChannelMetricsCommand()
	if cmd == nil {
		t.Fatal("resolveChannelMetricsCommand returned nil, want a command")
	}
	msg := cmd().(channelMetricsResolvedMsg)
	model = model.applyChannelMetrics(msg)

	if !model.metrics.followerCountKnown || model.metrics.followerCount != 42 {
		t.Fatalf("followerCount = %d known=%v, want 42/true", model.metrics.followerCount, model.metrics.followerCountKnown)
	}
	if !model.metrics.subscriberCountKnown || model.metrics.subscriberCount != 7 {
		t.Fatalf("subscriberCount = %d known=%v, want 7/true", model.metrics.subscriberCount, model.metrics.subscriberCountKnown)
	}

	line := model.formatStatusMetrics(model.metricsNow(), false)
	if !strings.Contains(line, "followers=42") || !strings.Contains(line, "subs=7") {
		t.Fatalf("status metrics = %q, want followers=42 and subs=7", line)
	}
}

func TestChannelMetricsNilLookupsSkipNetwork(t *testing.T) {
	model := newMockModel("example", config.Default())
	if cmd := model.resolveChannelMetricsCommand(); cmd != nil {
		t.Fatal("resolveChannelMetricsCommand with no lookups = non-nil, want nil")
	}
	if cmd := model.scheduleChannelMetricsTick(); cmd != nil {
		t.Fatal("scheduleChannelMetricsTick with no lookups = non-nil, want nil")
	}
}

func TestChannelMetricsErrorLeavesCountsUnknown(t *testing.T) {
	model := newMockModel("example", config.Default())
	useBroadcast(&model, "123", broadcast.Ports{
		Followers:     &appFakeFollowerLookup{err: errors.New("twitch says no")},
		Subscriptions: &appFakeSubscriptionLookup{err: errors.New("twitch says no")},
	})

	msg := model.resolveChannelMetricsCommand()().(channelMetricsResolvedMsg)
	model = model.applyChannelMetrics(msg)
	if model.metrics.followerCountKnown || model.metrics.subscriberCountKnown {
		t.Fatalf("counts known after error = follower:%v sub:%v, want both false", model.metrics.followerCountKnown, model.metrics.subscriberCountKnown)
	}
}

func TestChannelMetricsAnnotatesRosterOnlyForOwnChannel(t *testing.T) {
	newModelWithFollowerPage := func(username string) shellModel {
		cfg := config.Default()
		cfg.Twitch.Username = username
		model := newMockModel("example", cfg)
		useBroadcast(&model, "", broadcast.Ports{
			Followers: &appFakeFollowerLookup{page: broadcast.FollowersPage{Total: 1, Followers: []broadcast.Follower{
				{UserID: "1", UserLogin: "viewer", UserName: "Viewer"},
			}}},
		})
		model.activeChannelState().roster.ObserveMessage(twitch.ChatMessage{AuthorLogin: "viewer", Timestamp: time.Now()})
		return model
	}
	followerPage := broadcast.FollowersPage{Total: 1, Followers: []broadcast.Follower{
		{UserID: "1", UserLogin: "viewer", UserName: "Viewer"},
	}}

	watching := newModelWithFollowerPage("streamer")
	watching = watching.applyChannelMetrics(channelMetricsResolvedMsg{followers: followerPage})
	entry, ok := watching.activeChannelState().roster.Lookup("viewer")
	if !ok {
		t.Fatal("roster entry for viewer missing")
	}
	if entry.FollowKnown {
		t.Fatal("roster annotated from the logged-in user's followers while watching another channel")
	}

	own := newModelWithFollowerPage("example")
	own = own.applyChannelMetrics(channelMetricsResolvedMsg{followers: followerPage})
	entry, ok = own.activeChannelState().roster.Lookup("viewer")
	if !ok || !entry.FollowKnown {
		t.Fatal("roster not annotated while watching the logged-in user's own channel")
	}
}

func TestChannelMetricsTickReschedulesAndResolvesAgain(t *testing.T) {
	model := newMockModel("example", config.Default())
	useBroadcast(&model, "123", broadcast.Ports{Followers: &appFakeFollowerLookup{page: broadcast.FollowersPage{Total: 1}}})

	cmd := model.scheduleChannelMetricsTick()
	if cmd == nil {
		t.Fatal("scheduleChannelMetricsTick returned nil, want a tick command")
	}
	if !model.metrics.channelMetricsTickScheduled {
		t.Fatal("channelMetricsTickScheduled = false after scheduling, want true")
	}
	if again := model.scheduleChannelMetricsTick(); again != nil {
		t.Fatal("scheduleChannelMetricsTick returned non-nil while already scheduled, want nil")
	}

	updated, batchCmd := model.Update(channelMetricsTickMsg{})
	model = updated.(shellModel)
	if !model.metrics.channelMetricsTickScheduled {
		t.Fatal("channelMetricsTickScheduled = false after tick fired and rescheduled, want true")
	}
	if batchCmd == nil {
		t.Fatal("Update(channelMetricsTickMsg{}) returned nil command")
	}
}
