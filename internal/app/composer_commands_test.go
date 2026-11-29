package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

// TestComposerCommandsAfterChannelsWaitForAChannel pins the order enter
// tries a draft in (FEAT-025): /channels runs with no channel open, and
// every other draft, valid command or not, meets the no-channel guard first.
func TestComposerCommandsAfterChannelsWaitForAChannel(t *testing.T) {
	for _, draft := range []string{"/clip", "/clip T-2m T-4m", "/me waves", "/me", "hello"} {
		t.Run(draft, func(t *testing.T) {
			h := &shellHarness{t: t, m: emptyChannelModel(t, livechattest.NewFake(1))}
			h.m.focus = focusComposer

			cmd := h.press(tea.KeyPressMsg{Text: draft}, tea.KeyPressMsg{Code: tea.KeyEnter})

			if cmd != nil {
				t.Fatal("enter with no channel open returned a command, want none")
			}
			if got := h.composer(); got != draft {
				t.Fatalf("composer = %q, want the draft %q kept", got, draft)
			}
			if got := h.notice(); !strings.HasPrefix(got, "no channel open: /channels") {
				t.Fatalf("notice = %q, want the no-channel hint", got)
			}
		})
	}
}

// TestClipCommandDropsTheReplyTarget pins that /clip clears the draft and
// the reply it was aimed at: a clip is not a reply.
func TestClipCommandDropsTheReplyTarget(t *testing.T) {
	h := noticeHarness(t)
	useBroadcast(&h.m, "123", broadcast.Ports{Clips: &appFakeClipManager{}})
	h.channel("example").composer.replyTo = &composerReplyContext{MessageID: "m1", Author: "viewer"}
	h.channel("example").composer.text = "/clip"

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
		t.Fatal("/clip returned no command, want the clip request")
	}
	if got := h.composer(); got != "" {
		t.Fatalf("composer = %q, want cleared", got)
	}
	if got := h.reply(); got != nil {
		t.Fatalf("reply = %+v, want cleared", got)
	}
}
