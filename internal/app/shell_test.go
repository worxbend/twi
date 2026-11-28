package app

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestApplyStreamStatusResultsUpdatesLiveOfflineAndViewers(t *testing.T) {
	cfg := config.Default()
	cfg.DefaultChannels = []string{"alpha", "beta"}
	model := newUnpolledModel("alpha", cfg)

	startedAt := time.Date(2026, 7, 12, 18, 0, 0, 0, time.UTC)
	model.applyStreamStatusResults([]twitch.StreamInfo{
		{UserLogin: "alpha", Live: true, StartedAt: startedAt, ViewerCount: 99},
		{UserLogin: "beta", Live: false},
	})

	alpha := model.channels.ensure("alpha")
	if !alpha.live || alpha.viewerCount != 99 || !alpha.liveSince.Equal(startedAt) {
		t.Fatalf("alpha state = %+v, want live with viewer_count 99 and matching liveSince", alpha)
	}
	beta := model.channels.ensure("beta")
	if beta.live || !beta.liveSince.IsZero() {
		t.Fatalf("beta state = %+v, want offline with zero liveSince", beta)
	}
	if len(model.activity.activityLog) != 0 {
		t.Fatalf("activityLog after first poll = %#v, want empty (baseline only)", model.activity.activityLog)
	}
}

func TestApplyStreamStatusResultsLogsLiveOfflineTransitionsAfterBaseline(t *testing.T) {
	cfg := config.Default()
	cfg.DefaultChannels = []string{"alpha"}
	model := newUnpolledModel("alpha", cfg)

	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: false}})
	if len(model.activity.activityLog) != 0 {
		t.Fatalf("activityLog after baseline poll = %#v, want empty", model.activity.activityLog)
	}

	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: true}})
	if len(model.activity.activityLog) != 1 || model.activity.activityLog[0].Kind != activityStreamStatus || model.activity.activityLog[0].Text != "stream went live" {
		t.Fatalf("activityLog after going live = %#v, want one \"stream went live\" entry", model.activity.activityLog)
	}

	// Polling again with the same live status must not re-report it.
	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: true}})
	if len(model.activity.activityLog) != 1 {
		t.Fatalf("activityLog after repeat poll = %#v, want still 1 entry", model.activity.activityLog)
	}

	model.applyStreamStatusResults([]twitch.StreamInfo{{UserLogin: "alpha", Live: false}})
	if len(model.activity.activityLog) != 2 || model.activity.activityLog[1].Text != "stream went offline" {
		t.Fatalf("activityLog after going offline = %#v, want a second \"stream went offline\" entry", model.activity.activityLog)
	}
}

func TestStatusLineShowsLiveOrOfflineAtSufficientWidth(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	model.channels.ensure("alpha").live = false

	offline := model.statusLine(100)
	if !strings.Contains(offline, "OFFLINE") {
		t.Fatalf("status line missing OFFLINE badge:\n%s", offline)
	}

	model.channels.ensure("alpha").live = true
	model.channels.ensure("alpha").liveSince = time.Time{}
	live := model.statusLine(100)
	if !strings.Contains(live, "LIVE") {
		t.Fatalf("status line missing LIVE badge:\n%s", live)
	}
}

func TestStatusLineOmitsMetricsWhenNarrow(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	narrow := model.statusLine(40)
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
