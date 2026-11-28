package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsAssignStableDistinctUsernameColors(t *testing.T) {
	options := DefaultOptions(80)
	message := twitch.ChatMessage{AuthorLogin: "alice", DisplayName: "Alice", Text: "hello", Type: twitch.MessageTypeChat}
	first, ok := firstKind(Rows(message, options), FragmentUsername)
	if !ok {
		t.Fatal("alice username fragment missing")
	}
	second, ok := firstKind(Rows(message, options), FragmentUsername)
	if !ok || second.Style.Foreground != first.Style.Foreground {
		t.Fatalf("same username colors = %q and %q, want stable", first.Style.Foreground, second.Style.Foreground)
	}
	message.AuthorLogin = "bob"
	message.DisplayName = "Bob"
	bob, ok := firstKind(Rows(message, options), FragmentUsername)
	if !ok {
		t.Fatal("bob username fragment missing")
	}
	if bob.Style.Foreground == first.Style.Foreground {
		t.Fatalf("alice and bob shared username color %q", bob.Style.Foreground)
	}
}

func TestTextRowUsesFallbackAuthor(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		AuthorLogin: "login",
		Text:        "message",
	}

	rows := plainRows(msg, 80)
	if len(rows) == 0 {
		t.Fatal("plainRows returned no rows")
	}
	row := rows[0]

	if !strings.Contains(row, "login") {
		t.Fatalf("row = %q, want fallback author login", row)
	}
}
