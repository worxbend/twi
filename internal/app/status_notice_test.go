package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

// noticeHarness is a live shell on #example with the animation clock off, so
// notices only change when a test moves the frame clock itself.
func noticeHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := &shellHarness{t: t, m: newLiveModelWithClock("example", cfg, livechattest.NewFake(1), nil)}
	h.m.focus = focusComposer
	return h
}

// TestClipInFlightLeavesComposerSendStateAlone checks FEAT-014: a clip in
// flight is a notice in the status line. The composer keeps reporting chat
// delivery only, so it stays "ready" and keeps the last send's feedback.
func TestClipInFlightLeavesComposerSendStateAlone(t *testing.T) {
	h := noticeHarness(t)
	useBroadcast(&h.m, "123", broadcast.Ports{Clips: &appFakeClipManager{}})
	h.channel("example").sending.report(composerSendSucceeded, "accepted")
	h.channel("example").composer.text = "/clip"

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
		t.Fatal("/clip returned no command, want the clip request")
	}

	if label, _ := composerStateLabel(h.m); label != "sent" {
		t.Fatalf("composer state = %q while a clip is in flight, want the last send's %q", label, "sent")
	}
	if got := h.channel("example").sending.feedback; got != "accepted" {
		t.Fatalf("send feedback = %q, want the last send's %q", got, "accepted")
	}
	status := h.statusLine()
	for _, want := range []string{"clip: creating...", "send: accepted"} {
		if !strings.Contains(status, want) {
			t.Fatalf("status line %q is missing %q", status, want)
		}
	}
}

// TestDisplayToggleNoticeKeepsSendFeedback checks FEAT-014: a display toggle
// no longer overwrites real send feedback such as "rate limited", and its
// notice is global, so it follows the user to another channel.
func TestDisplayToggleNoticeKeepsSendFeedback(t *testing.T) {
	h := noticeHarness(t)
	h.channel("example").sending.report(composerSendRateLimited, "rate limited: slow down")

	h.press(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})

	if got := h.channel("example").sending.feedback; got != "rate limited: slow down" {
		t.Fatalf("send feedback = %q after a toggle, want it kept", got)
	}
	if got := h.notice(); got != "layout grouped" {
		t.Fatalf("notice = %q, want %q", got, "layout grouped")
	}
	if status := h.statusLine(); !strings.Contains(status, "layout grouped") || !strings.Contains(status, "send: rate limited: slow down") {
		t.Fatalf("status line %q, want the toggle notice and the send feedback", status)
	}
	openChannel(&h.m, "other")
	if got := h.notice(); got != "layout grouped" {
		t.Fatalf("notice on another channel = %q, want the global %q", got, "layout grouped")
	}
}

// TestNoChannelOpenIsANotice checks FEAT-014: enter with nothing open
// explains itself in the status line without marking a send as failed.
func TestNoChannelOpenIsANotice(t *testing.T) {
	model := emptyChannelModel(t, livechattest.NewFake(1))
	h := &shellHarness{t: t, m: model}
	h.m.focus = focusComposer

	h.press(tea.KeyPressMsg{Text: "hello"}, tea.KeyPressMsg{Code: tea.KeyEnter})

	if got := h.composer(); got != "hello" {
		t.Fatalf("composer = %q, want the draft kept", got)
	}

	if label, _ := composerStateLabel(h.m); label != "ready" {
		t.Fatalf("composer state = %q, want %q: nothing was sent", label, "ready")
	}
	if got := h.notice(); !strings.HasPrefix(got, "no channel open: /channels") {
		t.Fatalf("notice = %q, want the no-channel hint", got)
	}
}

// TestComposerCapIsANotice checks FEAT-014: a paste cut at Twitch's limit is
// reported as a notice, not as send feedback.
func TestComposerCapIsANotice(t *testing.T) {
	h := noticeHarness(t)
	insertComposerText(&h.m, strings.Repeat("x", 700))

	if got := h.notice(); got != draftCappedFeedback {
		t.Fatalf("notice = %q, want %q", got, draftCappedFeedback)
	}
	if got := h.channel("example").sending.feedback; got != "" {
		t.Fatalf("send feedback = %q, want none: nothing was sent", got)
	}
}

// TestNoticesExpireByFrameClock checks that a finished notice leaves the
// status line once its lifetime passes on the frame clock, while a progress
// notice stays until its result replaces it.
func TestNoticesExpireByFrameClock(t *testing.T) {
	start := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	h := noticeHarness(t)
	h.send(frameMsg{At: start})
	h.press(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	h.channel("example").composer.notice = statusNotice{kind: noticeProgress, text: "clip: creating...", at: start}

	h.send(frameMsg{At: start.Add(statusNoticeLifetime - time.Millisecond)})
	if got := h.notice(); got != "clip: creating... | layout grouped" {
		t.Fatalf("notice before the lifetime = %q, want both notices", got)
	}

	h.send(frameMsg{At: start.Add(statusNoticeLifetime)})
	if got := h.notice(); got != "clip: creating..." {
		t.Fatalf("notice after the lifetime = %q, want only the progress notice", got)
	}
	if status := h.statusLine(); strings.Contains(status, "layout grouped") {
		t.Fatalf("status line %q still shows the expired notice", status)
	}
}

func TestStatusNoticeVisible(t *testing.T) {
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		notice statusNotice
		now    time.Time
		want   bool
	}{
		{name: "empty", notice: statusNotice{kind: noticeInfo, at: at}, now: at, want: false},
		{name: "fresh", notice: statusNotice{kind: noticeInfo, text: "x", at: at}, now: at, want: true},
		{name: "just before expiry", notice: statusNotice{kind: noticeError, text: "x", at: at}, now: at.Add(statusNoticeLifetime - 1), want: true},
		{name: "expired", notice: statusNotice{kind: noticeSuccess, text: "x", at: at}, now: at.Add(statusNoticeLifetime), want: false},
		{name: "progress never expires", notice: statusNotice{kind: noticeProgress, text: "x", at: at}, now: at.Add(time.Hour), want: true},
		{name: "stopped frame clock", notice: statusNotice{kind: noticeInfo, text: "x", at: at}, now: time.Time{}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.notice.visible(tt.now); got != tt.want {
				t.Fatalf("visible(%v) = %v, want %v", tt.now, got, tt.want)
			}
		})
	}
}
