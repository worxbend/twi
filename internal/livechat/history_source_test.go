package livechat

import (
	"context"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

func TestHistoryMapperRetainsActionAndModerationMetadata(t *testing.T) {
	t.Parallel()
	expires := time.Date(2026, 10, 12, 12, 30, 0, 0, time.UTC)
	record := automation.Record{Type: "message", MessageKind: "action", Text: "waves", Channel: automation.Channel{ID: "observed-id", Login: "observed"}, SourceChannel: &automation.Channel{ID: "source-id", Login: "source"}}
	message := historyChatMessage(record)
	if message.Type != twitch.MessageTypeAction || message.SourceChannelLogin != "source" {
		t.Fatalf("action metadata lost: %+v", message)
	}
	record.Type = string(twitch.ModerationUserTimedOut)
	record.BanDurationMS = 30000
	record.TimeoutExpiresAt = &expires
	record.TargetUserID = "target"
	record.DeliveryID = "delivery"
	event := historyModerationEvent(record)
	if event.BanDuration != 30*time.Second || !event.ExpiresAt.Equal(expires) || event.SourceChannelID != "source-id" || event.TargetUserID != "target" || event.DeliveryID != "delivery" {
		t.Fatalf("moderation metadata lost: %+v", event)
	}
	record.BanDurationMS = 1<<63 - 1
	if event := historyModerationEvent(record); event.BanDuration != 0 {
		t.Fatalf("invalid duration overflow: %v", event.BanDuration)
	}
}

func TestHistoryMapperRetainsNoticeSystemTextAndActionActor(t *testing.T) {
	t.Parallel()
	notice := automation.Record{Type: "user_notice", Reason: "sub", ID: "unique", SystemText: "viewer subscribed", Text: "hello"}
	message := historyChatMessage(notice)
	if message.Text != "viewer subscribed hello" || message.Type != twitch.MessageTypeNotice || message.SystemEventID != "sub" || message.ID != "unique" {
		t.Fatalf("notice mapping=%+v", message)
	}
	notice.Text = notice.SystemText
	if message := historyChatMessage(notice); message.Text != "viewer subscribed" {
		t.Fatalf("duplicated notice body=%+v", message)
	}
	action := historyModerationEvent(automation.Record{Type: string(twitch.ModerationAction), Action: "vip", Moderator: &automation.Author{ID: "moderator-id", Login: "moderator"}, Reason: "reason"})
	if action.Type != twitch.ModerationAction || action.Action != "vip" || action.ModeratorID != "moderator-id" || action.ModeratorLogin != "moderator" || action.Reason != "reason" {
		t.Fatalf("action mapping=%+v", action)
	}
}

func TestHistorySourceRejectsNilOpener(t *testing.T) {
	t.Parallel()
	if src, err := NewHistorySource(context.Background(), nil, []string{"alpha"}, 10); err == nil || src != nil {
		t.Fatalf("NewHistorySource(nil opener) = %v, %v; want error", src, err)
	}
	if _, _, err := openHistoryFeed(context.Background(), nil, []string{"alpha"}, 10); err == nil {
		t.Fatal("openHistoryFeed(nil opener) = nil, want error")
	}
	nilStore := func() (HistoryStore, error) { return nil, nil }
	if _, _, err := openHistoryFeed(context.Background(), nilStore, []string{"alpha"}, 10); err == nil {
		t.Fatal("openHistoryFeed(nil store) = nil, want error")
	}
}
