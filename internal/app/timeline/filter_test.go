package timeline

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func TestTextHasMention(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		target string
		want   bool
	}{
		{name: "no at sign", text: "plain chat message", target: "alice", want: false},
		{name: "no at sign empty target", text: "plain chat message", target: "", want: false},
		{name: "trailing at sign", text: "hello @", target: "", want: false},
		{name: "non mention rune after at", text: "hello @! world", target: "", want: false},
		{name: "exact match", text: "hey @Alice!", target: "alice", want: true},
		{name: "double at prefix", text: "hey @@Alice", target: "alice", want: true},
		{name: "adjacent mentions", text: "@bob@alice", target: "alice", want: true},
		{name: "unicode mention", text: "hi @Zoë!", target: "zoë", want: true},
		{name: "prefix mismatch", text: "hi @alice_123", target: "alice", want: false},
		{name: "empty target matches any", text: "hi @someone", target: "", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := textHasMention(tt.text, tt.target); got != tt.want {
				t.Fatalf("textHasMention(%q, %q) = %v, want %v", tt.text, tt.target, got, tt.want)
			}
		})
	}
}

func TestTextHasMentionAllocations(t *testing.T) {
	plain := "this is a normal chat message without any mention at all"
	withAt := "hey @bob and @Zoë check out @Alice in chat"
	if allocs := testing.AllocsPerRun(100, func() { _ = textHasMention(plain, "alice") }); allocs != 0 {
		t.Fatalf("no-@ fast path allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = textHasMention(withAt, "alice") }); allocs != 0 {
		t.Fatalf("mention scan allocs = %v, want 0", allocs)
	}
	msg := twitch.ChatMessage{Text: plain}
	if MessageMentionsTarget(msg, "alice") {
		t.Fatal("unexpected mention match on plain message")
	}
}

func TestMessageIsErrorMatchesTagsIgnoringCase(t *testing.T) {
	tests := []struct {
		name    string
		message twitch.ChatMessage
		want    bool
	}{
		{"level error", twitch.ChatMessage{RawTags: map[string]string{"level": "error"}}, true},
		{"key and value case", twitch.ChatMessage{RawTags: map[string]string{" Severity ": " ERROR "}}, true},
		{"twi_type warning", twitch.ChatMessage{RawTags: map[string]string{"twi_type": "warning"}}, false},
		{"msg-id marker", twitch.ChatMessage{RawTags: map[string]string{"MSG-ID": "Invalid_User"}}, true},
		{"marker under another key", twitch.ChatMessage{RawTags: map[string]string{"display-name": "ErrorBot"}}, false},
		{"notice text", twitch.ChatMessage{Type: twitch.MessageTypeNotice, Text: "Login FAILED"}, true},
		{"chat text", twitch.ChatMessage{Text: "login failed"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MessageIsError(tt.message); got != tt.want {
				t.Fatalf("MessageIsError = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMessageIsErrorAllocations(t *testing.T) {
	message := twitch.ChatMessage{
		Text: "Hello Chat",
		RawTags: map[string]string{
			"display-name": "Alice", "color": "#FF4500", "badges": "Moderator/1",
			"msg-id": "highlighted-message", "Level": "Info",
		},
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = MessageIsError(message) }); allocs != 0 {
		t.Fatalf("MessageIsError allocs = %v, want 0", allocs)
	}
}
