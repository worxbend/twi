package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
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
