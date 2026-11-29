package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestLiveShellSelectsReplyContextAndEscCancelsWithoutLosingDraft(t *testing.T) {
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.activeChannelState().timeline.seedSettled([]twitch.ChatMessage{
		{
			ID:          "",
			Channel:     "example",
			Timestamp:   time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
			DisplayName: "system",
			Text:        "no ID",
			Type:        twitch.MessageTypeNotice,
		},
		{
			ID:          "parent-1",
			Channel:     "example",
			Timestamp:   time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC),
			DisplayName: "viewer",
			Text:        "question for chat",
			Type:        twitch.MessageTypeChat,
		},
	})
	model.activeChannelState().composer.text = "draft reply"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("select reply returned command %#v, want nil", cmd)
	}
	if model.activeChannelState().composer.replyTo == nil || model.activeChannelState().composer.replyTo.MessageID != "parent-1" {
		t.Fatalf("replyTo = %#v, want parent-1 context", model.activeChannelState().composer.replyTo)
	}
	for _, want := range []string{"Replying to viewer", "question for chat"} {
		if !strings.Contains(ansi.Strip(model.View().Content), want) {
			t.Fatalf("reply context view missing %q:\n%s", want, ansi.Strip(model.View().Content))
		}
	}

	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("esc returned command %#v, want nil", cmd)
	}
	if model.activeChannelState().composer.replyTo != nil {
		t.Fatalf("replyTo after esc = %#v, want nil", model.activeChannelState().composer.replyTo)
	}
	if got, want := model.activeChannelState().composer.text, "draft reply"; got != want {
		t.Fatalf("composerText after esc = %q, want %q", got, want)
	}
	if strings.Contains(ansi.Strip(model.View().Content), "Replying to viewer") {
		t.Fatalf("reply context still visible after esc:\n%s", ansi.Strip(model.View().Content))
	}
}

func TestLiveShellRStartsReplyModeAndReplySendUsesParentID(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{AcceptedAt: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.activeChannelState().timeline.seedSettled([]twitch.ChatMessage{
		{
			ID:          "parent-1",
			Channel:     "example",
			Timestamp:   time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC),
			DisplayName: "older",
			Text:        "older message",
			Type:        twitch.MessageTypeChat,
		},
		{
			ID:          "parent-2",
			Channel:     "example",
			Timestamp:   time.Date(2026, 7, 2, 12, 0, 2, 0, time.UTC),
			DisplayName: "latest",
			Text:        "latest message",
			Type:        twitch.MessageTypeChat,
		},
	})

	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{'r'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("r returned command %#v, want nil", cmd)
	}
	if model.activeChannelState().composer.replyTo == nil || model.activeChannelState().composer.replyTo.MessageID != "parent-2" || model.focus != focusComposer {
		t.Fatalf("reply mode = replyTo %#v focus %v, want latest parent and composer focus", model.activeChannelState().composer.replyTo, model.focus)
	}

	model.activeChannelState().composer.text = " thanks "
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("reply Enter returned nil command, want send command")
	}
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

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
	messages := model.activeChannelState().timeline.messages
	if len(messages) != 3 {
		t.Fatalf("messages after reply send = %d, want parents plus local reply: %#v", len(messages), messages)
	}
	local := messages[2]
	if local.Text != "thanks" || local.Reply == nil || local.Reply.ParentMessageID != "parent-2" {
		t.Fatalf("local reply message = %#v, want reply row targeting parent-2", local)
	}
	if model.activeChannelState().composer.replyTo != nil {
		t.Fatalf("replyTo after successful reply send = %#v, want nil", model.activeChannelState().composer.replyTo)
	}
}

func TestLiveShellFailedReplyRestoresReplyContext(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	model.activeChannelState().composer.replyTo = &composerReplyContext{MessageID: "parent-1", Author: "viewer", Text: "original"}
	model.activeChannelState().composer.text = "reply body"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

	if got, want := model.activeChannelState().composer.text, "reply body"; got != want {
		t.Fatalf("composerText after failed reply = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || model.activeChannelState().composer.replyTo.MessageID != "parent-1" {
		t.Fatalf("replyTo after failed reply = %#v, want parent-1", model.activeChannelState().composer.replyTo)
	}
}

func TestLiveShellFailedMixedQueueDoesNotMisapplyReplyContext(t *testing.T) {
	client := livechattest.NewFake(2)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	model.activeChannelState().composer.replyTo = &composerReplyContext{MessageID: "parent-1", Author: "viewer", Text: "original"}
	model.activeChannelState().composer.text = "reply body"

	updated, firstCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if firstCmd == nil {
		t.Fatal("first reply Enter returned nil command, want send command")
	}

	model.activeChannelState().composer.text = "plain followup"
	updated, secondCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if secondCmd != nil {
		t.Fatalf("queued follow-up returned command %#v while first send active, want nil", secondCmd)
	}

	completed := firstCmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

	for _, want := range []string{"reply body", "plain followup"} {
		if !strings.Contains(model.activeChannelState().composer.text, want) {
			t.Fatalf("composerText after failed mixed queue = %q, want it to contain %q", model.activeChannelState().composer.text, want)
		}
	}
	if model.activeChannelState().composer.replyTo != nil {
		t.Fatalf("replyTo after failed mixed queue = %#v, want nil to avoid wrong parent", model.activeChannelState().composer.replyTo)
	}
}
