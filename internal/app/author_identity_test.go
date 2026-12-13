package app

import (
	"testing"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// TestAuthorIdentityPerCase pins, for each mix of login, user ID and display
// name, the identity a row groups by, the identity that tints its rail and
// group header ("" for none), the name its group header shows, and the name
// a cheer activity line uses (UI-030).
func TestAuthorIdentityPerCase(t *testing.T) {
	tests := []struct {
		name          string
		message       twitch.ChatMessage
		group         chatGroupIdentity
		colorIdentity string
		headerLabel   string
		cheerName     string
	}{
		{name: "login only", message: twitch.ChatMessage{AuthorLogin: "alice"}, group: chatGroupIdentity{kind: 'a', value: "alice"}, colorIdentity: "alice", headerLabel: "alice", cheerName: "alice"},
		{name: "id only", message: twitch.ChatMessage{AuthorID: "1001"}, group: chatGroupIdentity{kind: 'a', value: "1001"}, colorIdentity: "1001", headerLabel: "", cheerName: "someone"},
		{name: "display name only", message: twitch.ChatMessage{DisplayName: "Viewer"}, group: chatGroupIdentity{kind: 'a', value: "Viewer"}, colorIdentity: "Viewer", headerLabel: "Viewer", cheerName: "Viewer"},
		{name: "id and display name", message: twitch.ChatMessage{AuthorID: "1001", DisplayName: "Viewer"}, group: chatGroupIdentity{kind: 'a', value: "1001"}, colorIdentity: "1001", headerLabel: "Viewer", cheerName: "Viewer"},
		{name: "all three", message: twitch.ChatMessage{AuthorLogin: "alice", AuthorID: "1001", DisplayName: "Alice"}, group: chatGroupIdentity{kind: 'a', value: "alice"}, colorIdentity: "alice", headerLabel: "Alice", cheerName: "Alice"},
		{name: "whitespace login", message: twitch.ChatMessage{AuthorLogin: "  ", AuthorID: "1001"}, group: chatGroupIdentity{kind: 'a', value: "1001"}, colorIdentity: "1001", headerLabel: "", cheerName: "someone"},
		{name: "notice with author", message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, AuthorLogin: "alice", DisplayName: "Alice"}, group: chatGroupIdentity{kind: 'a', value: "alice"}, colorIdentity: "", headerLabel: "Alice", cheerName: "Alice"},
		{name: "authorless notice", message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, ID: "n-1"}, group: chatGroupIdentity{kind: 'm', value: "n-1"}, colorIdentity: "", headerLabel: "", cheerName: "someone"},
		{name: "system", message: twitch.ChatMessage{Type: twitch.MessageTypeSystem}, group: chatGroupIdentity{}, colorIdentity: "", headerLabel: "", cheerName: "someone"},
		{name: "anonymous", message: twitch.ChatMessage{Type: twitch.MessageTypeChat}, group: chatGroupIdentity{}, colorIdentity: "", headerLabel: "", cheerName: "someone"},
	}
	m := newMockHarness(t, "alpha", config.Default(), nil).m
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := chatGroupIdentityOf(test.message); got != test.group {
				t.Errorf("chatGroupIdentityOf = %+v, want %+v", got, test.group)
			}
			wantColor := ""
			if test.colorIdentity != "" {
				wantColor = theme.IdentityColor(test.colorIdentity, []string{m.theme.Background, m.theme.Surface}, m.theme.Foreground)
			}
			if got := messageAuthorColor(m, test.message); got != wantColor {
				t.Errorf("messageAuthorColor = %q, want the color of %q (%q)", got, test.colorIdentity, wantColor)
			}
			if got := messageGroupAuthorLabel(test.message); got != test.headerLabel {
				t.Errorf("messageGroupAuthorLabel = %q, want %q", got, test.headerLabel)
			}
			test.message.Bits = 5
			if got, want := widget.CheerActivityText(test.message), test.cheerName+" cheered 5 bits"; got != want {
				t.Errorf("cheerActivityText = %q, want %q", got, want)
			}
		})
	}
}
