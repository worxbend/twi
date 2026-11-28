package app

import (
	"strings"
	"testing"
	"unicode/utf8"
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

// TestRestoreComposerTextJoinsFailedSends pins FEAT-030: failed sends come
// back as one joined draft with no cap, so it can exceed what Twitch takes.
func TestRestoreComposerTextJoinsFailedSends(t *testing.T) {
	state := &channelState{}
	part := strings.Repeat("x", 300)

	state.restoreComposerText(part, part)

	if got := utf8.RuneCountInString(state.composerText); got != 601 {
		t.Fatalf("restored draft holds %d runes, want 601 (FEAT-030)", got)
	}
}
