package render

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// TestAuthorColorAndLabelPerIdentityCase pins which author field colors the
// username and what name it prints, for each mix of login, user ID and
// display name (UI-030). colorIdentity "" means the palette foreground.
func TestAuthorColorAndLabelPerIdentityCase(t *testing.T) {
	tests := []struct {
		name          string
		message       twitch.ChatMessage
		colorIdentity string
		label         string
	}{
		{name: "login only", message: twitch.ChatMessage{AuthorLogin: "alice"}, colorIdentity: "alice", label: "alice"},
		{name: "id only", message: twitch.ChatMessage{AuthorID: "1001"}, colorIdentity: "1001", label: "unknown"},
		{name: "display name only", message: twitch.ChatMessage{DisplayName: "Viewer"}, colorIdentity: "Viewer", label: "Viewer"},
		{name: "id and display name", message: twitch.ChatMessage{AuthorID: "1001", DisplayName: "Viewer"}, colorIdentity: "1001", label: "Viewer"},
		{name: "all three", message: twitch.ChatMessage{AuthorLogin: "alice", AuthorID: "1001", DisplayName: "Alice"}, colorIdentity: "alice", label: "Alice"},
		{name: "whitespace login", message: twitch.ChatMessage{AuthorLogin: "  ", AuthorID: "1001"}, colorIdentity: "1001", label: "unknown"},
		{name: "whitespace display name", message: twitch.ChatMessage{AuthorLogin: "alice", DisplayName: "  "}, colorIdentity: "alice", label: "alice"},
		{name: "padded display name", message: twitch.ChatMessage{AuthorLogin: "alice", DisplayName: " Alice "}, colorIdentity: "alice", label: "Alice"},
		{name: "notice with author", message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, AuthorLogin: "alice", DisplayName: "Alice"}, colorIdentity: "alice", label: "Alice"},
		{name: "authorless notice", message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, ID: "n-1"}, colorIdentity: "", label: "notice"},
		{name: "system", message: twitch.ChatMessage{Type: twitch.MessageTypeSystem}, colorIdentity: "", label: "system"},
		{name: "anonymous", message: twitch.ChatMessage{Type: twitch.MessageTypeChat}, colorIdentity: "", label: "unknown"},
	}
	palette := theme.DefaultPalette()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wantColor := theme.IdentityColor(test.colorIdentity, []string{palette.Background, palette.Surface}, palette.Foreground)
			if got := usernameColor(test.message, palette); got != wantColor {
				t.Errorf("usernameColor = %q, want the color of %q (%q)", got, test.colorIdentity, wantColor)
			}
			if got := displayAuthor(test.message); got != test.label {
				t.Errorf("displayAuthor = %q, want %q", got, test.label)
			}
		})
	}
}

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

// TestGroupedHeaderMetaWrapsBetweenParts sweeps grouped headers with every
// author meta part from 40 to 200 cells. A header too wide for its row
// breaks between meta parts: no row starts or ends with the separator, each
// part stays whole on one row, and no row outgrows the width.
func TestGroupedHeaderMetaWrapsBetweenParts(t *testing.T) {
	now := time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)
	meta := AuthorMeta{
		Role: "broadcaster", SubscribedMonths: 26,
		FollowKnown: true, FollowsSince: now.Add(-420 * 24 * time.Hour),
		FirstSeen: now.Add(-8 * time.Minute), Now: now,
	}
	parts := []string{"broadcaster", "sub 26mo", "follows 1y", "seen 8m"}
	authors := []twitch.ChatMessage{
		{AuthorLogin: "nova_dev", DisplayName: "nova_dev"},
		{AuthorLogin: "another_login", DisplayName: "ThisIsAVeryLongDisplayName"},
	}
	wrapped := 0
	for _, msg := range authors {
		msg.Type, msg.Timestamp = twitch.MessageTypeChat, now.Add(-time.Minute)
		msg.Badges = []twitch.Badge{{SetID: "broadcaster", ID: "1"}, {SetID: "subscriber", ID: "12"}}
		for width := 40; width <= 200; width++ {
			opts := DefaultOptions(width)
			opts.Layout, opts.Assets, opts.FullUsername, opts.Meta = display.LayoutGrouped, FallbackAssetOptions(), true, meta
			rows := Rows(msg, opts)
			for index, row := range rows {
				plain := strings.TrimSpace(row.Plain())
				if row.Width() > width || strings.HasPrefix(plain, "·") || strings.HasSuffix(plain, "·") {
					t.Fatalf("%s width %d row %d = %q (%d cells)", msg.DisplayName, width, index, row.Plain(), row.Width())
				}
			}
			if width < groupedMinWidthForAuthorMeta {
				continue
			}
			plain := rowsToPlain(rows)
			for _, part := range parts {
				if !slices.ContainsFunc(plain, func(row string) bool { return strings.Contains(row, part) }) {
					t.Fatalf("%s width %d lost or split %q: %q", msg.DisplayName, width, part, plain)
				}
			}
			if len(rows) > 1 && strings.Contains(plain[len(plain)-1], parts[len(parts)-1]) {
				wrapped++
			}
		}
	}
	if wrapped == 0 {
		t.Fatal("no header wrapped its meta; the sweep tests nothing")
	}
}
