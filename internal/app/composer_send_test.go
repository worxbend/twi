package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestQueueComposerSendBareMeKeepsDraftAndExplains(t *testing.T) {
	model := composerTestModel(t)
	model.activeChannelState().composerText = "/me"

	updated, cmd := model.queueComposerSend()

	if cmd != nil {
		t.Fatal("bare /me started a send command; want feedback instead")
	}
	state := updated.activeChannelState()
	if state.composerText != "/me" {
		t.Fatalf("composerText = %q, want the bare /me draft kept", state.composerText)
	}
	if state.sendState != composerSendFailed {
		t.Fatalf("sendState = %q, want %q", state.sendState, composerSendFailed)
	}
	if state.sendFeedback != "usage: /me <action>" {
		t.Fatalf("sendFeedback = %q, want a usage hint", state.sendFeedback)
	}
}

func TestQueueComposerSendMeActionStillQueues(t *testing.T) {
	model := composerTestModel(t)
	model.services.client = NewFakeChatClient(1)
	model.activeChannelState().composerText = "/me waves"

	updated, cmd := model.queueComposerSend()

	if cmd == nil {
		t.Fatal("no send command started for /me waves")
	}
	state := updated.activeChannelState()
	if state.composerText != "" {
		t.Fatalf("composerText = %q, want cleared after queueing", state.composerText)
	}
	if state.activeSend == nil || !state.activeSend.Action || state.activeSend.Text != "waves" {
		t.Fatalf("activeSend = %#v, want action send with text %q", state.activeSend, "waves")
	}
}
func TestFullSendQueueRetainsDraft(t *testing.T) {
	model := composerTestModel(t)
	model.services.client = NewFakeChatClient(1)
	state := model.activeChannelState()
	state.sendQueue = make([]queuedComposerSend, maxPendingComposerSends)
	state.composerText = "keep this draft"
	updated, cmd := model.queueComposerSend()
	state = updated.activeChannelState()
	if cmd != nil || state.composerText != "keep this draft" || len(state.sendQueue) != maxPendingComposerSends || state.sendState != composerSendFailed {
		t.Fatal("queue pressure changed draft or scheduled work")
	}
}

// TestRestoreComposerTextJoinsFailedSends checks FEAT-030: failed sends come
// back as one joined draft capped at what Twitch takes, and the cap note joins
// the failure feedback instead of replacing it.
func TestRestoreComposerTextJoinsFailedSends(t *testing.T) {
	state := &channelState{sendFeedback: "rate limited"}
	part := strings.Repeat("x", 300)

	state.restoreComposerText(part, part)

	if got := utf8.RuneCountInString(state.composerText); got != twitch.MaxChatMessageRunes {
		t.Fatalf("restored draft holds %d runes, want %d (FEAT-030)", got, twitch.MaxChatMessageRunes)
	}
	if want := "rate limited; " + draftCappedFeedback; state.sendFeedback != want {
		t.Fatalf("feedback = %q, want %q", state.sendFeedback, want)
	}
}

// TestRateLimitedSendFailureShowsRateLimited is the T-187 regression: the IRC
// client returns RateLimited together with an error, and the composer checked
// the error first, so a refused send read "failed" instead of "rate limited".
func TestRateLimitedSendFailureShowsRateLimited(t *testing.T) {
	client := NewFakeChatClient(1)
	detail := twitch.ErrSendQueueFull.Error()
	if err := client.QueueSendResult(SendResult{RateLimited: true, Detail: detail}, twitch.ErrSendQueueFull); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.channel("example").composerText = "slow down?"

	h.run(h.press(tea.KeyPressMsg{Code: tea.KeyEnter}))

	if got, want := h.channel("example").sendState, composerSendRateLimited; got != want {
		t.Fatalf("sendState = %q, want %q", got, want)
	}
	if got := h.composer(); got != "slow down?" {
		t.Fatalf("composer = %q, want the draft restored for a retry", got)
	}
	if want := "rate limited: " + detail; h.channel("example").sendFeedback != want {
		t.Fatalf("sendFeedback = %q, want %q", h.channel("example").sendFeedback, want)
	}
}
