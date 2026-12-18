package fromtwitch

import (
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

func TestNoticeCodesAreNotDeliveryIdentity(t *testing.T) {
	r, ok := Record(twitch.Event{Kind: twitch.EventNotice, Notice: twitch.Notice{ID: "msg_ratelimit", Channel: "alpha", Text: "Slow down"}}, time.Now(), "irc")
	if !ok || r.ID != "" || r.Reason != "msg_ratelimit" {
		t.Fatal("notice code incorrectly used as stable message identity", r)
	}
}
func TestUserNoticeIdentityMatchesIRCAndEventSub(t *testing.T) {
	event := twitch.Event{Kind: twitch.EventUserNotice, UserNotice: twitch.UserNotice{ID: "unique-notice", MessageID: "sub", Channel: "alpha", SystemText: "subscription notice"}}
	r, ok := Record(event, time.Now(), "eventsub")
	if !ok || r.ID != "unique-notice" || r.Reason != "sub" || r.Text != "subscription notice" {
		t.Fatal(r)
	}
}

func TestMappedMetadataOwnsCopies(t *testing.T) {
	params := map[string]string{"months": "12"}
	badges := []twitch.Badge{{SetID: "subscriber", ID: "12"}}
	fragments := []twitch.MessageFragment{{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{ID: "25"}}}
	event := twitch.Event{Kind: twitch.EventUserNotice, UserNotice: twitch.UserNotice{ID: "unique", MessageID: "resub", Channel: "alpha", Params: params, Badges: badges, Fragments: fragments}}
	record, ok := Record(event, time.Now(), "eventsub")
	if !ok {
		t.Fatal("notice absent")
	}
	params["months"] = "changed"
	badges[0].ID = "changed"
	fragments[0].Text = "changed"
	if record.NoticeParameters["months"] != "12" || record.Badges[0].ID != "12" || record.Fragments[0].Text != "Kappa" {
		t.Fatalf("mapper aliases input metadata=%+v", record)
	}
	moderatorParams := map[string]string{"wait_time_seconds": "30"}
	event = twitch.Event{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Type: twitch.ModerationAction, Channel: "alpha", Parameters: moderatorParams, TargetName: "Viewer", ModeratorName: "Moderator", ModeratorID: "mod"}}
	record, ok = Record(event, time.Now(), "eventsub")
	if !ok {
		t.Fatal("moderation absent")
	}
	moderatorParams["wait_time_seconds"] = "changed"
	if record.ModerationParameters["wait_time_seconds"] != "30" || record.Author.DisplayName != "Viewer" || record.Moderator.DisplayName != "Moderator" {
		t.Fatalf("moderation metadata=%+v", record)
	}
}

func TestRecordTimeSource(t *testing.T) {
	t.Parallel()
	received := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	stamped := received.Add(-time.Second)
	tests := []struct {
		name       string
		timestamp  time.Time
		transport  automation.Transport
		wantAt     time.Time
		wantSource string
	}{
		{name: "no timestamp uses receive time", transport: automation.TransportIRC, wantAt: received, wantSource: automation.TimeSourceReceived},
		{name: "irc timestamp", timestamp: stamped, transport: automation.TransportIRC, wantAt: stamped, wantSource: "irc_server"},
		{name: "eventsub timestamp", timestamp: stamped, transport: automation.TransportEventSub, wantAt: stamped, wantSource: "eventsub_envelope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			events := []twitch.Event{
				{Kind: twitch.EventMessage, Message: twitch.ChatMessage{Channel: "alpha", Timestamp: tt.timestamp}},
				{Kind: twitch.EventUserNotice, UserNotice: twitch.UserNotice{Channel: "alpha", Timestamp: tt.timestamp}},
				{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Type: twitch.ModerationChatCleared, Channel: "alpha", Timestamp: tt.timestamp}},
			}
			for _, event := range events {
				r, ok := Record(event, received, tt.transport)
				if !ok || !r.EventAt.Equal(tt.wantAt) || r.TimeSource != tt.wantSource || !r.ReceivedAt.Equal(received) {
					t.Fatalf("kind %s: ok=%v event_at=%v time_source=%q received_at=%v", event.Kind, ok, r.EventAt, r.TimeSource, r.ReceivedAt)
				}
			}
		})
	}
}

func TestRecordSkipsKindsWithoutRecord(t *testing.T) {
	t.Parallel()
	for _, kind := range []twitch.EventKind{twitch.EventConnection, twitch.EventRoomState} {
		if _, ok := Record(twitch.Event{Kind: kind}, time.Now(), automation.TransportIRC); ok {
			t.Fatalf("kind %s produced a record", kind)
		}
	}
}

// The record's channel login is twitch.ChannelKey of the event's channel, the
// key history and the channel selection compare it with: no "#", no
// surrounding whitespace, lower case.
func TestRecordNormalizesChannelLogin(t *testing.T) {
	t.Parallel()
	for _, channel := range []string{"#Alpha", "Alpha", " #Alpha", "#Alpha\t", " alpha \n"} {
		r, ok := Record(twitch.Event{Kind: twitch.EventNotice, Notice: twitch.Notice{Channel: channel}}, time.Now(), automation.TransportIRC)
		if !ok || r.Channel.Login != "alpha" {
			t.Errorf("Record(channel %q): channel login=%q ok=%v, want alpha", channel, r.Channel.Login, ok)
		}
	}
}
