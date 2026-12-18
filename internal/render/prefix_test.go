package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsPreserveFullUsernameWhenNarrow(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "exceptionally_long_viewer_name",
		Type:        twitch.MessageTypeChat,
		Text:        "hello chat",
	}

	rows := Rows(msg, DefaultOptions(18))
	plain := rowsToPlain(rows)
	joined := strings.Join(plain, "")
	if !strings.Contains(joined, "exceptionally_long_viewer_name") {
		t.Fatalf("rows truncated username\nrows: %#v", plain)
	}
	if !strings.Contains(strings.ReplaceAll(joined, " ", ""), ":hellochat") {
		t.Fatalf("rows missing message content\nrows: %#v", plain)
	}
	for _, row := range rows {
		if row.Width() > 18 {
			t.Fatalf("row width = %d, want <= 18: %q", row.Width(), row.Plain())
		}
	}
}

func TestRowsExposeActionFragment(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "dancer",
		Type:        twitch.MessageTypeAction,
		Text:        "waves at chat",
	}

	rows := Rows(msg, DefaultOptions(80))
	if got, want := rows[0].Plain(), "20:00 * dancer waves at chat"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}
	if !hasKind(rows, FragmentAction) {
		t.Fatalf("rows missing %s fragment: %#v", FragmentAction, rows)
	}
}

// TestInlineContinuationDropsBadgeAndName pins the inline group rhythm: the
// first message of an author's group draws avatar, clock, badges and name;
// a continuation draws only its clock, in the same column, and its text, and
// its wrapped lines start at that text column.
func TestInlineContinuationDropsBadgeAndName(t *testing.T) {
	msg := twitch.ChatMessage{
		AuthorLogin: "nova_dev", DisplayName: "nova_dev", Type: twitch.MessageTypeChat,
		Timestamp: time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC),
		Badges:    []twitch.Badge{{SetID: "moderator", ID: "1"}},
		Text:      "grouped layout is really nice for reading back through the whole pane",
	}
	opts := DefaultOptions(40)
	opts.Assets = FallbackAssetOptions()
	opts.Meta.Now = msg.Timestamp.Add(90 * time.Second)
	head := Rows(msg, opts)
	opts.ContinuesGroup = true
	continued := Rows(msg, opts)

	for _, kind := range []FragmentKind{FragmentUsername, FragmentBadge} {
		if !hasKind(head, kind) {
			t.Fatalf("first message lost its %s: %q", kind, rowsToPlain(head))
		}
		if hasKind(continued, kind) {
			t.Fatalf("continuation repeats the %s: %q", kind, rowsToPlain(continued))
		}
	}
	// The clock is right-aligned in a clock time's width after the avatar.
	textColumn := opts.Assets.AvatarWidthCells + timestampWidth
	for name, rows := range map[string][]Row{"first": head, "continuation": continued} {
		if got := strings.Index(rows[0].Plain(), "1m ") + len("1m "); got != textColumn {
			t.Fatalf("%s clock ends at column %d, want %d: %q", name, got, textColumn, rows[0].Plain())
		}
	}
	plain := rowsToPlain(continued)
	if len(plain) < 2 {
		t.Fatalf("continuation did not wrap at 40 cells: %q", plain)
	}
	if want := strings.Repeat(" ", opts.Assets.AvatarWidthCells) + "   1m grouped"; !strings.HasPrefix(plain[0], want) {
		t.Fatalf("continuation row 0 = %q, want prefix %q", plain[0], want)
	}
	for _, row := range plain[1:] {
		if text := strings.TrimLeft(row, " "); len(row)-len(text) != textColumn {
			t.Fatalf("continuation wraps to column %d, want %d: %q", len(row)-len(text), textColumn, plain)
		}
	}
}
