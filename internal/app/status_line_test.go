package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/goldentest"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/theme"
)

// statusLineGoldenWidths are the widths every status scene is pinned at,
// from a cramped split pane to a width that drops nothing. Segments come and
// go by priority (chrome.FitStrip), so these sample the range rather than
// name thresholds.
var statusLineGoldenWidths = []int{20, 26, 34, 42, 50, 60, 72, 96, 120, 160, statusLineReadWidth}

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

// statusScenes are the status bar states the goldens and the sweep cover.
var statusScenes = []struct {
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

// TestStatusLineGolden pins the status bar, styling included, at a range of
// widths in several states. A reshape of the chrome status bar must leave
// every golden byte-identical; regenerate with
//
//	go test ./internal/app -run TestStatusLineGolden -update
//
// only for a deliberate visual change, and review the diff.
func TestStatusLineGolden(t *testing.T) {
	for _, scene := range statusScenes {
		t.Run(scene.name, func(t *testing.T) {
			h := scene.setup(t)
			var golden strings.Builder
			for _, width := range statusLineGoldenWidths {
				styled := h.statusLineAt(width)
				fmt.Fprintf(&golden, "-- width %d --\n%s\n%q\n", width, ansi.Strip(styled), styled)
			}
			path := filepath.Join("testdata", "status_line", scene.name+".golden")
			goldentest.Assert(t, path, golden.String())
		})
	}
}

// TestStatusLineWidthSweepKeepsSegmentsWhole draws every status scene at
// every width from 200 down to 1: the line is exactly the width, it is the
// placed segments in order, and every placed segment is whole or ends in
// the ellipsis, never clipped mid-word. A segment that is not placed is
// absent, and once gone it stays gone at every narrower width.
func TestStatusLineWidthSweepKeepsSegmentsWhole(t *testing.T) {
	for _, scene := range statusScenes {
		t.Run(scene.name, func(t *testing.T) {
			h := scene.setup(t)
			snapshot := harnessStatusSnapshot(h)
			segments := chrome.StatusSegments(snapshot, theme.For(theme.DefaultPalette()))
			wider := map[string]bool{}
			for width := 200; width >= 1; width-- {
				line := ansi.Strip(h.statusLineAt(width))
				if got := ansi.StringWidth(line); got != width {
					t.Fatalf("width %d: line is %d cells: %q", width, got, line)
				}
				placed := chrome.FitStrip(segments, width)
				assertSegmentsWholeOrCut(t, width, line, placed)
				shown := map[string]bool{}
				for _, segment := range placed {
					if text := segment.Text(); width < 200 && !wider[text] {
						t.Fatalf("width %d: %q came back after a wider bar dropped it", width, text)
					}
					shown[segment.Text()] = true
				}
				wider = shown
			}
		})
	}
}

func assertSegmentsWholeOrCut(t *testing.T, width int, line string, placed []chrome.Placed) {
	t.Helper()
	rest := line
	for _, segment := range placed {
		drawn, whole := segment.Drawn(), segment.Text()
		if drawn != whole {
			cut := strings.TrimRight(drawn, " ")
			if !strings.HasSuffix(cut, widget.Ellipsis) || !strings.HasPrefix(whole, strings.TrimSuffix(cut, widget.Ellipsis)) {
				t.Fatalf("width %d: segment %q drawn as %q, want it whole or cut with %q", width, whole, drawn, widget.Ellipsis)
			}
		}
		_, after, found := strings.Cut(rest, drawn)
		if !found {
			t.Fatalf("width %d: line %q does not show segment %q in order", width, line, drawn)
		}
		rest = after
	}
}

// TestRenderStatusBarNeedsNoModel draws the bar from a hand-built snapshot.
func TestRenderStatusBarNeedsNoModel(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	snapshot := chrome.StatusSnapshot{
		Channel: chrome.StatusChannel{Open: true, Status: livechat.ConnectionConnected, Count: 1},
		Focus:   "chat",
	}
	// 44 cells: the connection state, then the right zone keeps focus and
	// memory, the highest telemetry priorities, and drops the rest whole.
	want := " ● connected" + strings.Repeat(" ", 11) + "mem 0MB · focus chat "
	if got := ansi.Strip(chrome.RenderStatusBar(snapshot, 44, tokens)); got != want {
		t.Fatalf("RenderStatusBar = %q, want %q", got, want)
	}
	if got := chrome.RenderStatusBar(snapshot, 0, tokens); got != "" {
		t.Fatalf("RenderStatusBar at width 0 = %q, want empty", got)
	}
}

// TestStatusLineTextUsesReadableTokens pins the status bar's text roles:
// labels, details and quiet text use HintText (Muted made readable),
// values body text, and the separators Faint. nord separates HintText from
// Faint, so a label drawn in the decoration color fails.
func TestStatusLineTextUsesReadableTokens(t *testing.T) {
	tokens := theme.For(theme.Presets()["nord"])
	if tokens.HintText == tokens.Faint {
		t.Fatal("nord fixture no longer separates HintText from Faint")
	}
	snapshot := chrome.StatusSnapshot{
		Channel: chrome.StatusChannel{Open: true, Detail: "reconnecting", Count: 2},
		Vitals:  chrome.Vitals{CPUKnown: true, CPU: 1, MemoryMB: 2},
		Focus:   "chat",
	}
	want := map[string]string{
		"reconnecting": tokens.HintText, "cpu ": tokens.HintText, "mem ": tokens.HintText,
		"channels ": tokens.HintText, "focus ": tokens.HintText, "anim ": tokens.HintText,
		"1%": tokens.Text, "2MB": tokens.Text, "2": tokens.Text, "chat": tokens.Text,
	}
	for _, segment := range chrome.StatusSegments(snapshot, tokens) {
		for _, run := range segment.Runs {
			if color, ok := want[run.Text]; ok && run.Foreground != color {
				t.Errorf("%q foreground = %q, want %q", run.Text, run.Foreground, color)
			}
		}
	}
	line := chrome.RenderStatusBar(snapshot, 200, tokens)
	if separator := widget.StyledText(" · ", tokens.Faint, tokens.Surface, false); !strings.Contains(line, separator) {
		t.Fatalf("status bar has no Faint separator: %q", line)
	}
}

// TestStatusSemanticTextUsesReadableTokens pins the status-line text that
// used to draw the raw success, warning, and error fills. Catppuccin Latte's
// hues miss 4.5:1, so a call site that still uses the fill fails this.
func TestStatusSemanticTextUsesReadableTokens(t *testing.T) {
	tokens := theme.For(theme.Presets()["catppuccin-latte"])
	if tokens.SuccessText == tokens.Success || tokens.WarningText == tokens.Warning || tokens.ErrorText == tokens.Error {
		t.Fatal("catppuccin-latte no longer separates semantic text from the badge fills")
	}
	checks := []struct {
		name string
		got  string
		want string
	}{
		{"connected", widget.ConnectionStatusColor(livechat.ConnectionConnected, tokens), tokens.SuccessText},
		{"connecting", widget.ConnectionStatusColor(livechat.ConnectionConnecting, tokens), tokens.WarningText},
		{"failed", widget.ConnectionStatusColor(livechat.ConnectionFailed, tokens), tokens.ErrorText},
		{"progress notice", widget.NoticeColor(widget.NoticeProgress, tokens), tokens.WarningText},
		{"success notice", widget.NoticeColor(widget.NoticeSuccess, tokens), tokens.SuccessText},
		{"error notice", widget.NoticeColor(widget.NoticeError, tokens), tokens.ErrorText},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			if check.got != check.want {
				t.Fatalf("color = %q, want %q", check.got, check.want)
			}
		})
	}
	snapshot := chrome.StatusSnapshot{Channel: chrome.StatusChannel{Open: true, Unread: 2}}
	if !statusRunUses(chrome.StatusSegments(snapshot, tokens), "2 unread", tokens.WarningText) {
		t.Fatal("unread count is not drawn in WarningText")
	}
}

func statusRunUses(segments []chrome.Segment, text, foreground string) bool {
	for _, segment := range segments {
		for _, run := range segment.Runs {
			if run.Text == text {
				return run.Foreground == foreground
			}
		}
	}
	return false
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
	h.m.settings.notice = widget.StatusNotice{Kind: widget.NoticeInfo, Text: "preferences saved", At: statusLineFrameAt.Add(-widget.StatusNoticeLifetime)}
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
	focusComposerByKey(h)
	alpha := h.channel("alpha")
	alpha.stream = liveStatus{known: true}
	alpha.status = livechat.ConnectionState{Status: livechat.ConnectionReconnecting, Channel: "alpha", Detail: "retrying in 2s"}
	alpha.messageFilters.Toggle(timeline.MessageFilterNotices)
	h.channel("beta").timeline.unread = 7
	harnessUseSource(h, &statusLossClient{dropped: 143, malformed: 2})
	h.m.pendingClearChat = true
	h.m.notifications.Last = &SystemNotification{Title: "Raid", Body: "pixelforge"}
	return h
}

// statusSceneFeedback: a progress notice that never expires, a fresh
// global notice and a send status, which together hide the detail.
func statusSceneFeedback(t *testing.T) *shellHarness {
	h := statusLineHarness(t, "alpha", twoChannels)
	h.m.frames.lastFrameAt = statusLineFrameAt
	alpha := h.channel("alpha")
	alpha.composer.notice = widget.StatusNotice{
		Kind: widget.NoticeProgress,
		Text: "creating clip",
		At:   statusLineFrameAt.Add(-time.Minute),
	}
	alpha.sending.feedback = "rate limited: slow down"
	h.m.settings.notice = widget.StatusNotice{Kind: widget.NoticeSuccess, Text: "layout grouped", At: statusLineFrameAt.Add(-3 * time.Second)}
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
	h.channel("beta").composer.notice = widget.StatusNotice{Kind: widget.NoticeError, Text: "beta only"}
	h.m.recorder = &testChatRecorder{failures: make(chan error, 1)}
	h.m.recorderError = errors.New("disk full")
	focusSidebarByKey(h)
	return h
}
