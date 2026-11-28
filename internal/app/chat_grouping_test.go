package app

import (
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// TestContinuesActiveGroupAgreesWithAssignChatAuthorGroups pins the two
// grouping decisions to each other: the one predicted for a reveal frame
// (continuesActiveGroup) and the one drawn once the message settles
// (assignChatAuthorGroups). If they disagree, an animating message draws or
// drops an author header that the settled row then flips (SHELL-015,
// UI-028).
//
// The cases stay within ASCII. The two rules still differ for a few
// non-ASCII case pairs, such as "ſ" and "s", because one compares
// strings.ToLower keys and the other uses strings.EqualFold.
func TestContinuesActiveGroupAgreesWithAssignChatAuthorGroups(t *testing.T) {
	chat := func(message twitch.ChatMessage) twitch.ChatMessage {
		message.Channel = "alpha"
		if message.Type == "" {
			message.Type = twitch.MessageTypeChat
		}
		return message
	}
	tests := []struct {
		name     string
		previous twitch.ChatMessage
		message  twitch.ChatMessage
		want     bool
	}{
		{name: "same login", previous: chat(twitch.ChatMessage{AuthorLogin: "alice"}), message: chat(twitch.ChatMessage{AuthorLogin: "alice"}), want: true},
		{name: "login case variant", previous: chat(twitch.ChatMessage{AuthorLogin: "Alice"}), message: chat(twitch.ChatMessage{AuthorLogin: "aLICE"}), want: true},
		{name: "login with surrounding space", previous: chat(twitch.ChatMessage{AuthorLogin: " alice "}), message: chat(twitch.ChatMessage{AuthorLogin: "alice"}), want: true},
		{name: "different logins", previous: chat(twitch.ChatMessage{AuthorLogin: "alice"}), message: chat(twitch.ChatMessage{AuthorLogin: "bob"}), want: false},
		{name: "login wins over display name", previous: chat(twitch.ChatMessage{AuthorLogin: "alice", DisplayName: "Viewer"}), message: chat(twitch.ChatMessage{AuthorLogin: "bob", DisplayName: "Viewer"}), want: false},
		{name: "same ID only", previous: chat(twitch.ChatMessage{AuthorID: "user-1"}), message: chat(twitch.ChatMessage{AuthorID: "USER-1"}), want: true},
		{name: "different ID only", previous: chat(twitch.ChatMessage{AuthorID: "user-1", DisplayName: "Viewer"}), message: chat(twitch.ChatMessage{AuthorID: "user-2", DisplayName: "Viewer"}), want: false},
		{name: "same display name only", previous: chat(twitch.ChatMessage{DisplayName: "Viewer"}), message: chat(twitch.ChatMessage{DisplayName: "viewer"}), want: true},
		{name: "different display names only", previous: chat(twitch.ChatMessage{DisplayName: "Viewer"}), message: chat(twitch.ChatMessage{DisplayName: "Other"}), want: false},
		{name: "login matches ID-only identity", previous: chat(twitch.ChatMessage{AuthorLogin: "alice"}), message: chat(twitch.ChatMessage{AuthorID: "alice"}), want: true},
		{name: "same message ID only", previous: chat(twitch.ChatMessage{ID: "m-1"}), message: chat(twitch.ChatMessage{ID: "M-1"}), want: true},
		{name: "different message IDs only", previous: chat(twitch.ChatMessage{ID: "m-1"}), message: chat(twitch.ChatMessage{ID: "m-2"}), want: false},
		{name: "author never matches message ID", previous: chat(twitch.ChatMessage{AuthorLogin: "x"}), message: chat(twitch.ChatMessage{ID: "x"}), want: false},
		{name: "anonymous system lines", previous: chat(twitch.ChatMessage{Type: twitch.MessageTypeSystem, SystemEventID: "status"}), message: chat(twitch.ChatMessage{Type: twitch.MessageTypeSystem, SystemEventID: "status"}), want: false},
		{name: "authorless notices", previous: chat(twitch.ChatMessage{ID: "notice-1", Type: twitch.MessageTypeNotice, SystemEventID: "raid"}), message: chat(twitch.ChatMessage{ID: "notice-2", Type: twitch.MessageTypeNotice, SystemEventID: "raid"}), want: false},
		{name: "notice then chat by its author", previous: chat(twitch.ChatMessage{ID: "notice-1", AuthorLogin: "alice", Type: twitch.MessageTypeNotice}), message: chat(twitch.ChatMessage{AuthorLogin: "alice"}), want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newMockHarness(t, "alpha", config.Default(), nil)
			state := h.channel("alpha")
			state.messages = []twitch.ChatMessage{test.previous}
			state.activeOrder = nil
			state.activeMessages = map[string]twitch.ChatMessage{}

			predicted := h.m.continuesActiveGroup(test.message)
			blocks := []chatRowBlock{{message: test.previous}, {message: test.message}}
			assignChatAuthorGroups(blocks)
			settled := blocks[1].continuesGroup

			if predicted != settled {
				t.Fatalf("continuesActiveGroup = %v, assignChatAuthorGroups continuesGroup = %v", predicted, settled)
			}
			if settled != test.want {
				t.Fatalf("continuesGroup = %v, want %v", settled, test.want)
			}
		})
	}
}
