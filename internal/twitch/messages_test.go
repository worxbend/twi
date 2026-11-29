package twitch_test

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func TestIsMentionRune(t *testing.T) {
	tests := []struct {
		name string
		r    rune
		want bool
	}{
		{name: "lower letter", r: 'a', want: true},
		{name: "upper letter", r: 'Z', want: true},
		{name: "digit", r: '7', want: true},
		{name: "underscore", r: '_', want: true},
		// unicode.IsLetter accepts any script, wider than Twitch's ASCII logins.
		{name: "non-ascii letter", r: 'é', want: true},
		{name: "hyphen", r: '-', want: false},
		{name: "at sign", r: '@', want: false},
		{name: "space", r: ' ', want: false},
		{name: "dot", r: '.', want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := twitch.IsMentionRune(tt.r); got != tt.want {
				t.Fatalf("IsMentionRune(%q) = %v, want %v", tt.r, got, tt.want)
			}
		})
	}
}

func TestChatMessageAuthorIdentity(t *testing.T) {
	tests := []struct {
		name      string
		message   twitch.ChatMessage
		key       string
		label     string
		hasAuthor bool
	}{
		{name: "login only", message: twitch.ChatMessage{AuthorLogin: "alice"}, key: "alice", label: "alice", hasAuthor: true},
		{name: "id only", message: twitch.ChatMessage{AuthorID: "1001"}, key: "1001", label: "", hasAuthor: true},
		{name: "display name only", message: twitch.ChatMessage{DisplayName: "Viewer"}, key: "Viewer", label: "Viewer", hasAuthor: true},
		{name: "id wins over display name", message: twitch.ChatMessage{AuthorID: "1001", DisplayName: "Viewer"}, key: "1001", label: "Viewer", hasAuthor: true},
		{name: "all three", message: twitch.ChatMessage{AuthorLogin: "alice", AuthorID: "1001", DisplayName: "Alice"}, key: "alice", label: "Alice", hasAuthor: true},
		{name: "fields are trimmed", message: twitch.ChatMessage{AuthorLogin: " alice ", DisplayName: " Alice "}, key: "alice", label: "Alice", hasAuthor: true},
		{name: "whitespace login is blank", message: twitch.ChatMessage{AuthorLogin: "  ", AuthorID: "1001"}, key: "1001", label: "", hasAuthor: true},
		{name: "whitespace display name falls back to login", message: twitch.ChatMessage{AuthorLogin: "alice", DisplayName: "  "}, key: "alice", label: "alice", hasAuthor: true},
		{name: "key keeps case", message: twitch.ChatMessage{AuthorLogin: "İvy"}, key: "İvy", label: "İvy", hasAuthor: true},
		{name: "notice with author", message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, AuthorLogin: "alice"}, key: "alice", label: "alice", hasAuthor: false},
		{name: "system", message: twitch.ChatMessage{Type: twitch.MessageTypeSystem, AuthorLogin: "twi"}, key: "twi", label: "twi", hasAuthor: false},
		{name: "anonymous", message: twitch.ChatMessage{Type: twitch.MessageTypeChat}, key: "", label: "", hasAuthor: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.message.AuthorKey(); got != tt.key {
				t.Errorf("AuthorKey() = %q, want %q", got, tt.key)
			}
			if got := tt.message.AuthorLabel(); got != tt.label {
				t.Errorf("AuthorLabel() = %q, want %q", got, tt.label)
			}
			if got := tt.message.HasAuthor(); got != tt.hasAuthor {
				t.Errorf("HasAuthor() = %v, want %v", got, tt.hasAuthor)
			}
		})
	}
}
