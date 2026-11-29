package livechat

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// These tests pin the event mappers ServiceSource uses. They port the
// mapping assertions of the old live chat client's bridge tests, which
// reached the mappers only through that client.

func TestStateFromConnectionEvent(t *testing.T) {
	at := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	authErr := errors.Join(twitch.ErrAuthFailed, errors.New("login failed for oauth:secret-token"))
	tests := []struct {
		name       string
		event      twitch.ConnectionEvent
		wantStatus ConnectionStatus
		wantDetail string
	}{
		{"connect", twitch.ConnectionEvent{Type: twitch.ConnectionEventConnect, At: at}, ConnectionConnected, "joined Twitch IRC"},
		{"reconnect keeps the reason", twitch.ConnectionEvent{Type: twitch.ConnectionEventReconnect, At: at, Reason: ":tmi.twitch.tv RECONNECT"}, ConnectionReconnecting, ":tmi.twitch.tv RECONNECT"},
		{"clean disconnect", twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect, At: at}, ConnectionDisconnected, "Twitch IRC disconnected"},
		{"auth disconnect is actionable", twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect, At: at, Err: authErr}, ConnectionFailed, authFailedDetail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stateFromConnectionEvent(tt.event)
			if got.Status != tt.wantStatus || got.Detail != tt.wantDetail || !got.At.Equal(at) {
				t.Fatalf("state = %s %q at %v, want %s %q at %v", got.Status, got.Detail, got.At, tt.wantStatus, tt.wantDetail, at)
			}
		})
	}
}

// TestMessageFromNoticeMatchesErrorFilterByRawTagAndLeavesIDEmpty: the
// msg-id travels in RawTags, so the error filter matches without a failure
// word in the text (app's TestErrorFilterMatchesNoticeMsgIDRawTag),
// and ID stays empty so Twitch's reused msg-id never keys the row cache.
func TestMessageFromNoticeMatchesErrorFilterByRawTagAndLeavesIDEmpty(t *testing.T) {
	got := messageFromNotice(twitch.Notice{
		Channel: "example",
		ID:      "routine_notice",
		Text:    "Twitch notice",
		RawTags: map[string]string{"msg-id": "login_failed"},
	})

	if got.ID != "" || got.Type != twitch.MessageTypeNotice || got.Channel != "example" {
		t.Fatalf("notice message = %#v, want an id-less notice in #example", got)
	}
	if got.RawTags["msg-id"] != "login_failed" {
		t.Fatalf("notice message lost the msg-id raw tag the error filter matches: %#v", got)
	}
	if strings.Contains(strings.ToLower(got.Text), "failed") {
		t.Fatalf("notice text %q contains a failure word; want a raw-tag-only match", got.Text)
	}
}

func TestMessageFromUserNoticeCarriesRoomAndSystemEvent(t *testing.T) {
	at := time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC)
	got := messageFromUserNotice(twitch.UserNotice{
		ID:          "user-notice-1",
		Channel:     "example",
		RoomID:      "141981764",
		Timestamp:   at,
		AuthorLogin: "viewer",
		AuthorID:    "42",
		DisplayName: "Viewer",
		SystemText:  "Viewer subscribed.",
		Text:        "great stream",
		MessageID:   "raid",
		RawTags:     map[string]string{"msg-id": "raid"},
	})

	if got.ID != "user-notice-1" || got.Type != twitch.MessageTypeNotice || got.ChannelID != "141981764" || got.SystemEventID != "raid" {
		t.Fatalf("user notice message = %#v, want id, room id and system event carried", got)
	}
	if got.Text != "Viewer subscribed. great stream" || !got.Timestamp.Equal(at) || got.AuthorID != "42" {
		t.Fatalf("user notice message = %#v, want joined text, timestamp and author", got)
	}
}

func TestUserNoticeRawTags(t *testing.T) {
	tests := []struct {
		name    string
		notice  twitch.UserNotice
		want    map[string]string
		wantNil bool
	}{
		{name: "no tags and no event stays nil", notice: twitch.UserNotice{}, wantNil: true},
		{name: "empty tags and no event stays nil", notice: twitch.UserNotice{RawTags: map[string]string{}}, wantNil: true},
		{name: "missing msg-id is backfilled", notice: twitch.UserNotice{MessageID: "sub"}, want: map[string]string{"msg-id": "sub"}},
		{name: "empty tags get the backfill", notice: twitch.UserNotice{MessageID: "sub", RawTags: map[string]string{}}, want: map[string]string{"msg-id": "sub"}},
		{name: "a present msg-id is kept", notice: twitch.UserNotice{MessageID: "sub", RawTags: map[string]string{"msg-id": "raid", "room-id": "1"}}, want: map[string]string{"msg-id": "raid", "room-id": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := maps.Clone(tt.notice.RawTags)
			got := userNoticeRawTags(tt.notice, userNoticeSystemEventID(tt.notice))

			if tt.wantNil != (got == nil) || !maps.Equal(got, tt.want) {
				t.Fatalf("tags = %#v (nil %v), want %#v (nil %v)", got, got == nil, tt.want, tt.wantNil)
			}
			if !maps.Equal(tt.notice.RawTags, before) {
				t.Fatalf("input tags mutated to %#v, want %#v", tt.notice.RawTags, before)
			}
		})
	}
}

func TestNoticeDisplayFragmentsPreserveSystemAndObservedBody(t *testing.T) {
	t.Parallel()
	notice := twitch.UserNotice{SystemText: "viewer resubscribed", Text: "hello Kappa", Fragments: []twitch.MessageFragment{{Type: twitch.FragmentText, Text: "hello "}, {Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{ID: "25"}}}}
	displayed := messageFromUserNotice(notice)
	joined := ""
	for _, fragment := range displayed.Fragments {
		joined += fragment.Text
	}
	if displayed.Text != "viewer resubscribed hello Kappa" || joined != displayed.Text {
		t.Fatalf("notice text/fragments disagree: text=%q fragments=%q", displayed.Text, joined)
	}
	if len(notice.Fragments) != 2 || notice.Fragments[0].Text != "hello " {
		t.Fatal("display mapping mutated observed fragments")
	}
	record := automation.Record{Type: "user_notice", SystemText: notice.SystemText, Text: notice.Text, Fragments: []automation.Fragment{{Type: "text", Text: "hello "}, {Type: "emote", Text: "Kappa", ID: "25"}}}
	replay := historyChatMessage(record)
	joined = ""
	for _, fragment := range replay.Fragments {
		joined += fragment.Text
	}
	if joined != replay.Text {
		t.Fatalf("history notice text/fragments disagree: %q / %q", replay.Text, joined)
	}
}
