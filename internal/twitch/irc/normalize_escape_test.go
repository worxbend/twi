package irc

import (
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/adaptertest"
)

// escapePayload is text carrying control sequences a terminal would act on:
// clear the screen, move the cursor, set a scroll region, ring the bell.
const escapePayload = "hi\x1b[2J\x1b[10;10H\x1b[1;5r\x07there"

// TestNormalizersStripEscapesFromEveryDisplayedField enforces the invariant
// internal/textsafe states: every string that reaches the screen from outside
// is passed through Display first.
//
// It is implemented as a reflective walk rather than a list of assertions
// because the invariant is about *every* field, and a per-field test only
// covers the fields somebody remembered. Deleting the textsafe.Display call on
// SystemText, ParentText, a badge's Info, an emote's Name or a moderation
// target's login left the entire suite green before this existed.
func TestNormalizersStripEscapesFromEveryDisplayedField(t *testing.T) {
	user := gempir.User{
		Name:        "chatter" + escapePayload,
		DisplayName: "Chatter" + escapePayload,
		Color:       "#fff",
		Badges:      map[string]int{"moderator": 1},
	}
	tags := map[string]string{"first-msg": "1", "badge-info": "subscriber/" + escapePayload}

	events := map[string]func() twitch.Event{
		"PrivateMessage": func() twitch.Event {
			return NormalizePrivateMessage(gempir.PrivateMessage{
				ID: "id", Channel: "example", RoomID: "1", Time: time.Now(),
				User: user, Message: escapePayload, Tags: tags,
				Reply: &gempir.Reply{ParentMsgID: "p", ParentUserLogin: "parent" + escapePayload, ParentMsgBody: escapePayload},
			})
		},
		"NoticeMessage": func() twitch.Event {
			return NormalizeNoticeMessage(gempir.NoticeMessage{Channel: "example", MsgID: "id", Message: escapePayload})
		},
		"UserNoticeMessage": func() twitch.Event {
			return NormalizeUserNoticeMessage(gempir.UserNoticeMessage{
				ID: "id", Channel: "example", RoomID: "1", User: user,
				Message: escapePayload, SystemMsg: escapePayload, MsgID: "raid", Tags: tags,
			})
		},
		"ClearChatMessage": func() twitch.Event {
			return NormalizeClearChatMessage(gempir.ClearChatMessage{
				Channel: "example", TargetUsername: "target" + escapePayload, TargetUserID: "2",
			})
		},
		"ClearMessage": func() twitch.Event {
			return NormalizeClearMessage(gempir.ClearMessage{
				Channel: "example", Login: "login" + escapePayload, TargetMsgID: "m", Message: escapePayload,
			})
		},
		"UserStateMessage": func() twitch.Event {
			return NormalizeUserStateMessage(gempir.UserStateMessage{Channel: "example", User: user})
		},
		"RoomStateMessage": func() twitch.Event {
			return NormalizeRoomStateMessage(gempir.RoomStateMessage{Channel: "example", RoomID: "1"})
		},
		"UserJoinMessage": func() twitch.Event {
			return NormalizeUserJoinMessage(gempir.UserJoinMessage{Channel: "example", User: "user" + escapePayload}, time.Now())
		},
		"UserPartMessage": func() twitch.Event {
			return NormalizeUserPartMessage(gempir.UserPartMessage{Channel: "example", User: "user" + escapePayload}, time.Now())
		},
	}

	for name, build := range events {
		t.Run(name, func(t *testing.T) {
			adaptertest.AssertDisplaySafe(t, build(), ircRawFieldPaths...)
		})
	}
}
