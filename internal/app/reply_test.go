package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestLiveShellSelectsReplyContextAndEscCancelsWithoutLosingDraft(t *testing.T) {
	client := livechattest.NewFake(1)
	h := newLiveHarness(t, "example", config.Default(), client)
	h.channel("example").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "", Channel: "example", Timestamp: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC), DisplayName: "system", Text: "no ID", Type: twitch.MessageTypeNotice},
		{ID: "parent-1", Channel: "example", Timestamp: time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC), DisplayName: "viewer", Text: "question for chat", Type: twitch.MessageTypeChat},
	})
	h.setComposer("draft reply")

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyUp}); cmd != nil {
		t.Fatalf("select reply returned command %#v, want nil", cmd)
	}
	if h.reply() == nil || h.reply().MessageID != "parent-1" {
		t.Fatalf("replyTo = %#v, want parent-1 context", h.reply())
	}
	for _, want := range []string{"Replying to viewer", "question for chat"} {
		if !strings.Contains(h.view(), want) {
			t.Fatalf("reply context view missing %q:\n%s", want, h.view())
		}
	}

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEsc}); cmd != nil {
		t.Fatalf("esc returned command %#v, want nil", cmd)
	}
	if h.reply() != nil {
		t.Fatalf("replyTo after esc = %#v, want nil", h.reply())
	}
	if got, want := h.composer(), "draft reply"; got != want {
		t.Fatalf("composerText after esc = %q, want %q", got, want)
	}
	if strings.Contains(h.view(), "Replying to viewer") {
		t.Fatalf("reply context still visible after esc:\n%s", h.view())
	}
}

func TestLiveShellRStartsReplyModeAndReplySendUsesParentID(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{AcceptedAt: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.channel("example").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "parent-1", Channel: "example", Timestamp: time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC), DisplayName: "older", Text: "older message", Type: twitch.MessageTypeChat},
		{ID: "parent-2", Channel: "example", Timestamp: time.Date(2026, 7, 2, 12, 0, 2, 0, time.UTC), DisplayName: "latest", Text: "latest message", Type: twitch.MessageTypeChat},
	})

	if cmd := h.typeText("r"); cmd != nil {
		t.Fatalf("r returned command %#v, want nil", cmd)
	}
	if h.reply() == nil || h.reply().MessageID != "parent-2" || h.focus() != focusComposer {
		t.Fatalf("reply mode = replyTo %#v focus %v, want latest parent and composer focus", h.reply(), h.focus())
	}
	h.setComposer(" thanks ")
	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("reply Enter returned nil command, want send command")
	}
	h.send(cmd().(composerSendCompletedMsg))

	sent := client.SentRequests()
	if len(sent) != 1 {
		t.Fatalf("SentRequests length = %d, want 1", len(sent))
	}
	if got, want := sent[0].ReplyToMessageID, "parent-2"; got != want {
		t.Fatalf("ReplyToMessageID = %q, want %q", got, want)
	}
	if got, want := sent[0].Text, "thanks"; got != want {
		t.Fatalf("Text = %q, want %q", got, want)
	}
	if sent[0].Action {
		t.Fatalf("Action = true, want false for normal reply")
	}
	messages := h.messages()
	if len(messages) != 3 {
		t.Fatalf("messages after reply send = %d, want parents plus local reply: %#v", len(messages), messages)
	}
	local := messages[2]
	if local.Text != "thanks" || local.Reply == nil || local.Reply.ParentMessageID != "parent-2" {
		t.Fatalf("local reply message = %#v, want reply row targeting parent-2", local)
	}
	if h.reply() != nil {
		t.Fatalf("replyTo after successful reply send = %#v, want nil", h.reply())
	}
}

func TestLiveShellFailedReplyRestoresReplyContext(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setReply(&composerReplyContext{MessageID: "parent-1", Author: "viewer", Text: "original"})
	h.setComposer("reply body")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.send(cmd().(composerSendCompletedMsg))

	if got, want := h.composer(), "reply body"; got != want {
		t.Fatalf("composerText after failed reply = %q, want %q", got, want)
	}
	if h.reply() == nil || h.reply().MessageID != "parent-1" {
		t.Fatalf("replyTo after failed reply = %#v, want parent-1", h.reply())
	}
}

func TestLiveShellFailedMixedQueueDoesNotMisapplyReplyContext(t *testing.T) {
	client := livechattest.NewFake(2)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setReply(&composerReplyContext{MessageID: "parent-1", Author: "viewer", Text: "original"})
	h.setComposer("reply body")

	firstCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if firstCmd == nil {
		t.Fatal("first reply Enter returned nil command, want send command")
	}
	h.setComposer("plain followup")
	if secondCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); secondCmd != nil {
		t.Fatalf("queued follow-up returned command %#v while first send active, want nil", secondCmd)
	}

	h.send(firstCmd().(composerSendCompletedMsg))

	for _, want := range []string{"reply body", "plain followup"} {
		if !strings.Contains(h.composer(), want) {
			t.Fatalf("composerText after failed mixed queue = %q, want it to contain %q", h.composer(), want)
		}
	}
	if h.reply() != nil {
		t.Fatalf("replyTo after failed mixed queue = %#v, want nil to avoid wrong parent", h.reply())
	}
}
