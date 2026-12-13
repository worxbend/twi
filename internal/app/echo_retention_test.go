package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

func echoRetentionModel() shellModel {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.ScrollbackLimit = 32
	cfg.Chat.DefaultChannels = []string{"alpha"}
	return newShellModel("alpha", cfg, nil)
}
func TestLocalEchoTrackingRemainsBounded(t *testing.T) {
	for _, acknowledged := range []bool{false, true} {
		t.Run(fmt.Sprintf("acknowledged=%v", acknowledged), func(t *testing.T) {
			model := echoRetentionModel()
			for index := range 1000 {
				result := livechat.SendResult{QueuedAt: time.Now()}
				if acknowledged {
					result.MessageID = fmt.Sprintf("accepted-%d", index)
					result.AcceptedAt = result.QueuedAt
				}
				appendLocalEcho(&model, queuedComposerSend{ID: index, Channel: "alpha", Text: "sent body"}, result)
			}
			state := activeChannelState(model)
			maximum := 32 + scrollbackTrimMargin(32)
			if len(state.timeline.messages) > maximum || len(state.timeline.localEchoes) > maximum {
				t.Fatalf("retention exceeded: messages=%d echo IDs=%d maximum=%d", len(state.timeline.messages), len(state.timeline.localEchoes), maximum)
			}
			if !acknowledged && len(state.timeline.localEchoes) != 0 {
				t.Fatal("synthetic IRC IDs registered as expected Twitch echoes")
			}
			clearLocalChat(&model)
			if len(state.timeline.localEchoes) != 0 {
				t.Fatal("clear retained echo tracking")
			}
		})
	}
}
func TestObservedSelfMessageWinsRegardlessOfAcknowledgementOrder(t *testing.T) {
	for _, observedFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("observed-first=%v", observedFirst), func(t *testing.T) {
			model := echoRetentionModel()
			sent := queuedComposerSend{ID: 1, Channel: "alpha", Text: "hello"}
			result := livechat.SendResult{MessageID: "accepted-id", AcceptedAt: time.Now()}
			observed := twitch.ChatMessage{ID: "accepted-id", Channel: "alpha", AuthorLogin: "authenticated-user", Text: "hello", Timestamp: result.AcceptedAt, Type: twitch.MessageTypeChat, Provenance: twitch.Provenance{SourceChannelID: "source-id"}}
			if observedFirst {
				ingestMessage(&model, observed)
				appendLocalEcho(&model, sent, result)
			} else {
				appendLocalEcho(&model, sent, result)
				ingestMessage(&model, observed)
			}
			state := activeChannelState(model)
			if len(state.timeline.messages) != 1 || state.timeline.messages[0].SourceChannelID != "source-id" || len(state.timeline.localEchoes) != 0 {
				t.Fatalf("self message duplicated or observed data lost: messages=%+v echoes=%v", state.timeline.messages, state.timeline.localEchoes)
			}
		})
	}
}

func TestConfirmedMessageReplacesCachedEchoRowsOnNonEmptyTimeline(t *testing.T) {
	at := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	h := &shellHarness{t: t, m: echoRetentionModel()}
	h.resize(96, 20)

	// Seed an earlier message so the local echo lands at index > 0.
	ingestMessage(&h.m, twitch.ChatMessage{
		ID: "prior-msg", Channel: "alpha", AuthorLogin: "someone", DisplayName: "Someone",
		Text: "first", Timestamp: at, Type: twitch.MessageTypeChat,
	})
	appendLocalEcho(&h.m, queuedComposerSend{ID: 1, Channel: "alpha", Text: "hello"}, livechat.SendResult{
		MessageID: "echo-1", AcceptedAt: at.Add(time.Second),
	})

	// Render to populate rowCache for the local echo at index 1.
	before := h.view()
	if !strings.Contains(before, "me") {
		t.Fatalf("initial view missing local echo:\n%s", before)
	}
	state := h.channel("alpha")
	if _, cached := state.timeline.rowCache.entries["echo-1"]; !cached {
		t.Fatal("test setup: local echo was not cached in rowCache")
	}

	// Confirmed Twitch message arrives with the same ID and richer display name.
	ingestMessage(&h.m, twitch.ChatMessage{
		ID: "echo-1", Channel: "alpha", AuthorLogin: "me", DisplayName: "ConfirmedStreamer",
		Text: "hello", Timestamp: at.Add(time.Second), Type: twitch.MessageTypeChat,
	})

	after := h.view()
	if !strings.Contains(after, "ConfirmedStreamer") {
		t.Fatalf("confirmed message did not replace cached local echo rows:\n%s", after)
	}
}

func TestRemoveLocalEchoForgetsCachedRowsOnActiveRevealBranch(t *testing.T) {
	tl := &chatTimeline{
		activeMessages: make(map[string]twitch.ChatMessage),
		rowCache:       newChatRowCache(),
	}
	msg := twitch.ChatMessage{ID: "reveal-echo", AuthorLogin: "me", Text: "hello"}
	tl.markLocalEcho(msg.ID)
	tl.QueueReveal("r1", msg)
	tl.rowCache.seed(msg, render.Options{}, []render.Row{{}})

	if !tl.removeLocalEcho(msg.ID) {
		t.Fatal("removeLocalEcho() = false for active reveal echo, want true")
	}
	if _, cached := tl.rowCache.entries[msg.ID]; cached {
		t.Fatal("removeLocalEcho() left cached rows behind for active reveal echo")
	}
}
