package app

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

// configLoggedInAs is the default config for the account login, the account
// whose follower and subscriber counts the status bar polls.
func configLoggedInAs(login string) config.Config {
	cfg := config.Default()
	cfg.Twitch.Username = login
	return cfg
}

// newUnpolledModel is a shell whose channels have had no stream status poll
// yet. The mock seeds a known demo LIVE status, so a first poll against it
// would not be a baseline.
func newUnpolledModel(channel string, cfg config.Config) shellModel {
	return newLiveModelWithClock(channel, cfg, livechattest.NewFake(1), nil)
}

type formatStatusMetricsCase struct {
	name        string
	setup       func(model *shellModel, now time.Time)
	now         func(liveSince time.Time) time.Time
	recording   bool
	contains    []string
	notContains []string
}

var formatStatusMetricsCases = []formatStatusMetricsCase{
	{
		name: "offline without optional metrics",
		setup: func(model *shellModel, _ time.Time) {
			state := model.channels.activeState()
			state.stream.live = false
			state.stream.viewerCount = 0
		},
		now:         func(time.Time) time.Time { return time.Time{} },
		contains:    []string{"OFFLINE", "mem=0MB", "fps=0", "chat=0.0KB/s"},
		notContains: []string{"LIVE", "viewers=", "followers=", "subs=", "REC", "cpu="},
	},
	{
		name: "live with all metrics on own channel",
		setup: func(model *shellModel, now time.Time) {
			model.metrics.followerCount = 42
			model.metrics.followerCountKnown = true
			model.metrics.subscriberCount = 7
			model.metrics.subscriberCountKnown = true
			model.runtime.cpuAvailable = true
			model.runtime.cpuPercent = 25
			model.runtime.memoryMB = 64
			model.frames.frameTimestamps = make([]time.Time, 30)
			model.frames.lastFrameAt = now
			model.runtime.chatRate.Add(now, 1024)
		},
		now:         func(liveSince time.Time) time.Time { return liveSince.Add(90 * time.Second) },
		recording:   true,
		contains:    []string{"LIVE 1:30", "viewers=128", "followers=42", "subs=7", "REC", "cpu=25%", "mem=64MB", "fps=30", "chat=0.2KB/s"},
		notContains: []string{"OFFLINE"},
	},
}

func TestFormatStatusMetrics(t *testing.T) {
	for _, tt := range formatStatusMetricsCases {
		t.Run(tt.name, func(t *testing.T) {
			model := newMockModel("example", configLoggedInAs("example"))
			liveSince := model.channels.activeState().stream.since
			now := tt.now(liveSince)
			if tt.setup != nil {
				tt.setup(&model, now)
			}
			line := formatStatusMetrics(model, now, tt.recording)
			for _, want := range tt.contains {
				if !strings.Contains(line, want) {
					t.Errorf("formatStatusMetrics = %q, missing %q", line, want)
				}
			}
			for _, unwanted := range tt.notContains {
				if strings.Contains(line, unwanted) {
					t.Errorf("formatStatusMetrics = %q, unexpectedly contains %q", line, unwanted)
				}
			}
		})
	}
}

// FEAT-015: without a Get Streams result (no resolver, stream_status_mode=off,
// or the first poll still in flight) twi cannot tell live from offline, so
// the status bar claims neither until a poll answers.
func TestStatusBarShowsNoLiveBadgeUntilStatusIsKnown(t *testing.T) {
	h := newLiveHarness(t, "example", config.Default(), livechattest.NewFake(1))
	h.resize(160, 24)

	if view := h.view(); strings.Contains(view, "OFFLINE") {
		t.Fatalf("status bar shows OFFLINE before any stream status poll:\n%s", view)
	}

	h.send(streamStatusResolvedMsg{results: []broadcast.StreamInfo{{UserLogin: "example", Live: false}}})
	if view := h.view(); !strings.Contains(view, "OFFLINE") {
		t.Fatalf("status bar missing OFFLINE after a poll reported the stream offline:\n%s", view)
	}
}

// A shell with no stream resolver never gets a Get Streams result, so the
// status bar has no LIVE/OFFLINE part at all: the state `twi doctor` warns
// about when stream status polling is off or lacks credentials.
func TestStatusMetricPartsHaveNoLiveBadgeWithoutStreamResolver(t *testing.T) {
	t.Parallel()
	model := newUnpolledModel("example", config.Default())
	for _, part := range statusMetricParts(model, time.Time{}, false) {
		if part.Kind == widget.MetricLive {
			t.Fatalf("statusMetricParts has live badge %q without a stream resolver", part.Text)
		}
	}
}

// FEAT-015: follower/subscriber counts belong to the logged-in account, so
// the status bar shows them only while that account's own channel is active.
func TestStatusBarShowsAccountCountsOnlyOnOwnChannel(t *testing.T) {
	tests := []struct {
		name       string
		username   string
		wantCounts bool
	}{
		{name: "own channel", username: "example", wantCounts: true},
		{name: "own channel with different case", username: "Example", wantCounts: true},
		{name: "another channel", username: "someoneelse", wantCounts: false},
		{name: "no configured username", username: "", wantCounts: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLiveHarness(t, "example", configLoggedInAs(tt.username), livechattest.NewFake(1))
			useBroadcast(&h.m, "", broadcast.Ports{
				Followers:     &appFakeFollowerLookup{},
				Subscriptions: &appFakeSubscriptionLookup{},
			})
			h.resize(160, 24)

			h.send(channelMetricsResolvedMsg{
				followers:     broadcast.FollowersPage{Total: 42},
				subscriptions: broadcast.SubscriptionsPage{Total: 7},
			})

			view := h.view()
			for _, count := range []string{"followers=42", "subs=7"} {
				if got := strings.Contains(view, count); got != tt.wantCounts {
					t.Errorf("status bar contains %q = %v, want %v:\n%s", count, got, tt.wantCounts, view)
				}
			}
		})
	}
}

func TestStatusPulse(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		want bool
	}{
		{name: "zero time reads as on", now: time.Time{}, want: true},
		{name: "even half-second", now: time.UnixMilli(0), want: true},
		{name: "odd half-second", now: time.UnixMilli(500), want: false},
		{name: "next even half-second", now: time.UnixMilli(1000), want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statusPulse(tt.now); got != tt.want {
				t.Fatalf("statusPulse(%v) = %v, want %v", tt.now, got, tt.want)
			}
		})
	}
}

func TestRateWindow(t *testing.T) {
	base := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	type sample struct {
		at    time.Time
		bytes int
	}
	tests := []struct {
		name    string
		samples []sample
		at      time.Time
		want    int
	}{
		{
			name: "accumulate inside one second and the next",
			samples: []sample{
				{at: base, bytes: 10},
				{at: base.Add(200 * time.Millisecond), bytes: 15},
				{at: base.Add(time.Second), bytes: 7},
			},
			at:   base.Add(time.Second + 100*time.Millisecond),
			want: 32,
		},
		{
			name: "expire the bucket five seconds behind",
			samples: []sample{
				{at: base, bytes: 10},
				{at: base.Add(4 * time.Second), bytes: 7},
			},
			at:   base.Add(5 * time.Second),
			want: 7,
		},
		{
			name: "long gap keeps only the new second",
			samples: []sample{
				{at: base, bytes: 40},
				{at: base.Add(time.Minute), bytes: 3},
			},
			at:   base.Add(time.Minute),
			want: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var window rateWindow
			for _, sample := range tt.samples {
				window.Add(sample.at, sample.bytes)
			}
			if got := window.Sum(tt.at); got != tt.want {
				t.Fatalf("Sum = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRateRecordChatBytesDropsSamplesOlderThanTheWindow(t *testing.T) {
	model := newTestShellModel()
	at := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	model.runtime.chatRate.Add(at.Add(-time.Minute), 100)
	recordChatBytes(&model, twitch.ChatMessage{Text: "hello"}, at)
	if got := model.runtime.chatRate.Sum(at); got != len("hello") {
		t.Fatalf("Sum = %d, want %d", got, len("hello"))
	}
}

func TestStatusMemorySampleIsPositive(t *testing.T) {
	var model shellModel
	sampleResourceUsage(&model, time.Unix(1_700_000_000, 0))
	if model.runtime.memoryMB <= 0 {
		t.Fatalf("memoryMB = %v, want > 0 after one sample", model.runtime.memoryMB)
	}
}

// A 200ms chrome tick still samples CPU every tick and memory once a second.
func TestFrameCadenceSamplesResources(t *testing.T) {
	var model shellModel
	start := time.Unix(1_700_000_000, 0)

	sampleResourceUsage(&model, start)
	if !model.runtime.memSampleAt.Equal(start) {
		t.Fatalf("memSampleAt = %v, want the first tick %v", model.runtime.memSampleAt, start)
	}
	sampleResourceUsage(&model, start.Add(gradientPeriodFast))
	if !model.runtime.memSampleAt.Equal(start) {
		t.Fatal("memory was read again inside memSampleInterval")
	}
	if !model.runtime.cpuSampleAt.IsZero() && !model.runtime.cpuSampleAt.Equal(start.Add(gradientPeriodFast)) {
		t.Fatalf("cpuSampleAt = %v, want the 200ms tick", model.runtime.cpuSampleAt)
	}
	sampleResourceUsage(&model, start.Add(memSampleInterval))
	if !model.runtime.memSampleAt.Equal(start.Add(memSampleInterval)) {
		t.Fatalf("memSampleAt = %v, want the 1s tick", model.runtime.memSampleAt)
	}
}

func TestApplyStreamStatusResultsUpdatesLiveOfflineAndViewers(t *testing.T) {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newUnpolledModel("alpha", cfg)

	startedAt := time.Date(2026, 7, 12, 18, 0, 0, 0, time.UTC)
	applyStreamStatusResults(&model, []broadcast.StreamInfo{
		{UserLogin: "alpha", Live: true, StartedAt: startedAt, ViewerCount: 99},
		{UserLogin: "beta", Live: false},
	})

	alpha := model.channels.ensure("alpha")
	if !alpha.stream.live || alpha.stream.viewerCount != 99 || !alpha.stream.since.Equal(startedAt) {
		t.Fatalf("alpha state = %+v, want live with viewer_count 99 and matching liveSince", alpha)
	}
	beta := model.channels.ensure("beta")
	if beta.stream.live || !beta.stream.since.IsZero() {
		t.Fatalf("beta state = %+v, want offline with zero liveSince", beta)
	}
	if len(model.activity.Entries) != 0 {
		t.Fatalf("activityLog after first poll = %#v, want empty (baseline only)", model.activity.Entries)
	}
}

func TestApplyStreamStatusResultsLogsLiveOfflineTransitionsAfterBaseline(t *testing.T) {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha"}
	model := newUnpolledModel("alpha", cfg)
	applyStreamStatusResults(&model, []broadcast.StreamInfo{{UserLogin: "alpha", Live: false}})
	if len(model.activity.Entries) != 0 {
		t.Fatalf("activityLog after baseline poll = %#v, want empty", model.activity.Entries)
	}
	applyStreamStatusResults(&model, []broadcast.StreamInfo{{UserLogin: "alpha", Live: true}})
	if len(model.activity.Entries) != 1 || model.activity.Entries[0].Kind != widget.ActivityStreamStatus || model.activity.Entries[0].Text != "stream went live" {
		t.Fatalf("activityLog after going live = %#v, want one \"stream went live\" entry", model.activity.Entries)
	}
	applyStreamStatusResults( // Polling again with the same live status must not re-report it.
		&model, []broadcast.StreamInfo{{UserLogin: "alpha", Live: true}})
	if len(model.activity.Entries) != 1 {
		t.Fatalf("activityLog after repeat poll = %#v, want still 1 entry", model.activity.Entries)
	}
	applyStreamStatusResults(&model, []broadcast.StreamInfo{{UserLogin: "alpha", Live: false}})
	if len(model.activity.Entries) != 2 || model.activity.Entries[1].Text != "stream went offline" {
		t.Fatalf("activityLog after going offline = %#v, want a second \"stream went offline\" entry", model.activity.Entries)
	}
}

func TestStatusLineShowsLiveOrOfflineAtSufficientWidth(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	model.channels.ensure("alpha").stream.live = false

	offline := statusLine(model, 100)
	if !strings.Contains(offline, "OFFLINE") {
		t.Fatalf("status line missing OFFLINE badge:\n%s", offline)
	}

	model.channels.ensure("alpha").stream.live = true
	model.channels.ensure("alpha").stream.since = time.Time{}
	live := statusLine(model, 100)
	if !strings.Contains(live, "LIVE") {
		t.Fatalf("status line missing LIVE badge:\n%s", live)
	}
}

func TestStatusLineOmitsMetricsWhenNarrow(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	narrow := statusLine(model, 40)
	if strings.Contains(narrow, "OFFLINE") || strings.Contains(narrow, "LIVE") {
		t.Fatalf("narrow status line unexpectedly includes metrics:\n%s", narrow)
	}
}

func TestFormatElapsedRendersHoursOnlyWhenPresent(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0:00"},
		{90 * time.Second, "1:30"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"},
		{-time.Second, "0:00"},
	}
	for _, c := range cases {
		if got := formatElapsed(c.d); got != c.want {
			t.Fatalf("formatElapsed(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}
