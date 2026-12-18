package irc

import (
	"slices"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/adaptertest"
)

// ircRawFieldPaths are kept verbatim for the inspect panel (ADR 0012).
//
// RawTags and Params are the protocol's own key/value maps, kept verbatim so
// the inspect panel can show a message exactly as Twitch delivered it. They
// are sanitized where they are rendered, not here -- see
// widget.InspectRawTagsLine in internal/app/widget.
var ircRawFieldPaths = []string{
	"Message.RawTags", "Notice.RawTags", "UserNotice.RawTags", "UserNotice.Params",
	"RoomState.RawTags", "Moderation.RawTags", "UserState.RawTags", "Raw.RawTags",
}

// TestIRCNormalizersAreDisplaySafe holds the IRC adapter to the same
// assertion and payload as the EventSub escape test, so the two transports
// cannot drift apart (NET-001).
func TestIRCNormalizersAreDisplaySafe(t *testing.T) {
	const hostile = adaptertest.Hostile
	user := gempir.User{
		Name: "chatter" + hostile, DisplayName: "Chatter" + hostile,
		Color: "#fff", Badges: map[string]int{"moderator": 1},
	}
	tags := map[string]string{
		"first-msg":  "1",
		"badges":     adaptertest.HostileBadgeSet + "/" + adaptertest.HostileBadgeVersion,
		"badge-info": adaptertest.HostileBadgeSet + "/" + hostile,
	}

	events := map[string]twitch.Event{
		"PrivateMessage": NormalizePrivateMessage(gempir.PrivateMessage{
			ID: "id", Channel: "example", RoomID: "1", Time: time.Now(),
			User: user, Message: hostile, Tags: tags,
			Reply: &gempir.Reply{
				ParentMsgID: "p", ParentUserLogin: "parent" + hostile,
				ParentDisplayName: "Parent" + hostile, ParentMsgBody: hostile,
			},
		}),
		"NoticeMessage": NormalizeNoticeMessage(gempir.NoticeMessage{Channel: "example", MsgID: "id", Message: hostile}),
		"UserNoticeMessage": NormalizeUserNoticeMessage(gempir.UserNoticeMessage{
			ID: "id", Channel: "example", RoomID: "1", User: user,
			Message: hostile, SystemMsg: hostile, MsgID: "raid", Tags: tags,
		}),
		"ClearChatMessage": NormalizeClearChatMessage(gempir.ClearChatMessage{
			Channel: "example", TargetUsername: "target" + hostile, TargetUserID: "2",
		}),
		"ClearMessage": NormalizeClearMessage(gempir.ClearMessage{
			Channel: "example", Login: "login" + hostile, TargetMsgID: "m", Message: hostile,
		}),
		"UserStateMessage": NormalizeUserStateMessage(gempir.UserStateMessage{Channel: "example", User: user}),
		"UserJoinMessage":  NormalizeUserJoinMessage(gempir.UserJoinMessage{Channel: "example", User: "user" + hostile}, time.Now()),
		"UserPartMessage":  NormalizeUserPartMessage(gempir.UserPartMessage{Channel: "example", User: "user" + hostile}, time.Now()),
	}
	for name, event := range events {
		t.Run(name, func(t *testing.T) {
			adaptertest.AssertDisplaySafe(t, event, ircRawFieldPaths...)
		})
	}
	// The EventSub escape test holds its adapter to the same badge.
	want := []twitch.Badge{adaptertest.SafeHostileBadge()}
	if got := events["PrivateMessage"].Message.Badges; !slices.Equal(got, want) {
		t.Errorf("message badges = %+v, want %+v", got, want)
	}
	if got := events["UserNoticeMessage"].UserNotice.Badges; !slices.Equal(got, want) {
		t.Errorf("user notice badges = %+v, want %+v", got, want)
	}
}
