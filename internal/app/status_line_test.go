package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/theme"
)

// statusLineGoldenWidths are the status bar's segment thresholds: at each
// one a segment starts to fit, so a golden at every width pins both the
// segment and the exact width it appears at. The last width truncates
// nothing, so segments cut off at the thresholds are pinned too.
var statusLineGoldenWidths = []int{
	statusWidthChannelCount,
	statusWidthUnreadCount,
	statusWidthFocusOnly,
	statusWidthFilterSummary,
	statusWidthFeedback,
	statusWidthNotification,
	statusWidthCompactMetrics,
	statusWidthFullFocusInfo,
	statusWidthFullMetrics,
	statusWidthDetailMultiChannel,
	statusLineReadWidth,
}

// statusLineFrameAt is the fixed frame clock the timed scenes run on. Its
// half-second puts the LIVE and REC pulse on the dim beat.
var statusLineFrameAt = time.Date(2026, 7, 2, 21, 2, 3, 500_000_000, time.UTC)

// statusLossClient is a chat source that reports dropped messages and
// malformed notifications.
type statusLossClient struct {
	livechat.Source
	dropped   uint64
	malformed uint64
}

func (c *statusLossClient) DroppedMessages() uint64        { return c.dropped }
func (c *statusLossClient) MalformedNotifications() uint64 { return c.malformed }

// TestStatusLineGolden pins the status bar, styling included, at every
// segment threshold in several states. A reshape of status_line.go must
// leave every golden byte-identical; regenerate with
//
//	go test ./internal/app -run TestStatusLineGolden -update
//
// only for a deliberate visual change, and review the diff.
func TestStatusLineGolden(t *testing.T) {
	scenes := []struct {
		name  string
		setup func(t *testing.T) *shellHarness
	}{
		{name: "no-channel", setup: statusSceneNoChannel},
		{name: "connected-single", setup: statusSceneConnectedSingle},
		{name: "live-own-channel", setup: statusSceneLiveOwnChannel},
		{name: "alerts-multi-channel", setup: statusSceneAlerts},
		{name: "feedback-notices", setup: statusSceneFeedback},
		{name: "offline-multi-detail", setup: statusSceneOfflineDetail},
	}
	for _, scene := range scenes {
		t.Run(scene.name, func(t *testing.T) {
			h := scene.setup(t)
			var golden strings.Builder
			for _, width := range statusLineGoldenWidths {
				styled := h.statusLineAt(width)
				fmt.Fprintf(&golden, "-- width %d --\n%s\n%q\n", width, ansi.Strip(styled), styled)
			}
			path := filepath.Join("testdata", "status_line", scene.name+".golden")
			assertViewGolden(t, path, golden.String())
		})
	}
}

// TestRenderStatusBarNeedsNoModel draws the bar from a hand-built snapshot.
func TestRenderStatusBarNeedsNoModel(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	snapshot := statusSnapshot{
		Channel: statusChannel{Open: true, Name: "alpha", Status: livechat.ConnectionConnected, Count: 1},
		Focus:   "chat",
	}
	want := " #alpha connected focus=chat" + strings.Repeat(" ", 16)
	if got := ansi.Strip(renderStatusBar(snapshot, 44, tokens)); got != want {
		t.Fatalf("renderStatusBar = %q, want %q", got, want)
	}
	if got := renderStatusBar(snapshot, 0, tokens); got != "" {
		t.Fatalf("renderStatusBar at width 0 = %q, want empty", got)
	}
}

func statusLineHarness(t *testing.T, channel string, configure func(*config.Config)) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	if configure != nil {
		configure(&cfg)
	}
	return newMockHarness(t, channel, cfg, nil)
}

func twoChannels(cfg *config.Config) {
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
}

func statusSceneNoChannel(t *testing.T) *shellHarness {
	return statusLineHarness(t, "", nil)
}

// statusSceneConnectedSingle: one connected channel, stream status not yet
// known, and a notice that expired exactly at its lifetime.
func statusSceneConnectedSingle(t *testing.T) *shellHarness {
	h := statusLineHarness(t, "alpha", nil)
	h.channel("alpha").stream = liveStatus{}
	h.m.frames.lastFrameAt = statusLineFrameAt
	h.m.settings.notice = statusNotice{Kind: noticeInfo, Text: "preferences saved", At: statusLineFrameAt.Add(-statusNoticeLifetime)}
	return h
}

// statusSceneLiveOwnChannel: the logged-in account's own channel on air,
// with every telemetry figure, debug and history recording.
func statusSceneLiveOwnChannel(t *testing.T) *shellHarness {
	h := statusLineHarness(t, "alpha", func(cfg *config.Config) { cfg.UI.AnimationMode = "fast" })
	h.channel("alpha").stream = liveStatus{live: true, known: true, since: statusLineFrameAt.Add(-(time.Hour + 2*time.Minute + 3*time.Second)), viewerCount: 4321}
	h.m.frames.lastFrameAt = statusLineFrameAt
	h.m.settings.identity.Login = "alpha"
	h.m.metrics.followerCount, h.m.metrics.followerCountKnown = 1200, true
	h.m.metrics.subscriberCount, h.m.metrics.subscriberCountKnown = 34, true
	h.m.debugRecording = true
	h.m.recorder = &testChatRecorder{failures: make(chan error, 1)}
	h.m.runtime.cpuAvailable, h.m.runtime.cpuPercent, h.m.runtime.memoryMB = true, 12.4, 87.6
	return h
}

// statusSceneAlerts: two channels with every alert raised at once.
func statusSceneAlerts(t *testing.T) *shellHarness {
	h := statusLineHarness(t, "alpha", twoChannels)
	alpha := h.channel("alpha")
	alpha.stream = liveStatus{known: true}
	alpha.status = livechat.ConnectionState{Status: livechat.ConnectionReconnecting, Channel: "alpha", Detail: "retrying in 2s"}
	alpha.messageFilters.toggle(messageFilterNotices)
	h.channel("beta").timeline.unread = 7
	h.m.services.client = &statusLossClient{dropped: 143, malformed: 2}
	h.m.pendingClearChat = true
	h.m.notifications.Last = &SystemNotification{Title: "Raid", Body: "pixelforge"}
	h.m.focus = focusComposer
	return h
}

// statusSceneFeedback: a progress notice that never expires, a fresh
// global notice and a send status, which together hide the detail.
func statusSceneFeedback(t *testing.T) *shellHarness {
	h := statusLineHarness(t, "alpha", twoChannels)
	h.m.frames.lastFrameAt = statusLineFrameAt
	alpha := h.channel("alpha")
	alpha.composer.notice = statusNotice{
		Kind: noticeProgress,
		Text: "creating clip",
		At:   statusLineFrameAt.Add(-time.Minute),
	}
	alpha.sending.feedback = "rate limited: slow down"
	h.m.settings.notice = statusNotice{Kind: noticeSuccess, Text: "layout grouped", At: statusLineFrameAt.Add(-3 * time.Second)}
	return h
}

// statusSceneOfflineDetail: two channels, the active one offline, so the
// connection detail only fits at the widest threshold; history recording
// has failed.
func statusSceneOfflineDetail(t *testing.T) *shellHarness {
	h := statusLineHarness(t, "alpha", func(cfg *config.Config) {
		twoChannels(cfg)
		cfg.UI.AnimationMode = "reduced"
	})
	h.channel("alpha").stream = liveStatus{known: true}
	h.channel("alpha").status.Detail = "joined #alpha"
	h.channel("beta").composer.notice = statusNotice{Kind: noticeError, Text: "beta only"}
	h.m.recorder = &testChatRecorder{failures: make(chan error, 1)}
	h.m.recorderError = errors.New("disk full")
	h.m.focus = focusSidebar
	return h
}
