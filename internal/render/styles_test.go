package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsStyleFromCallerTokens(t *testing.T) {
	opts := DefaultOptions(80)
	opts.Tokens = theme.For(opts.Palette)
	opts.Tokens.Text = "#123456"

	if got := bodyForeground(t, Rows(stylesTestMessage(), opts)); got != "#123456" {
		t.Fatalf("body foreground = %q, want the caller's Text token %q", got, "#123456")
	}
}

// TestRowsStyleFollowsPaletteChanges guards the remembered stylesheet: a
// palette change, and a change back, must never reuse another theme's styles.
func TestRowsStyleFollowsPaletteChanges(t *testing.T) {
	light := theme.DefaultPalette()
	light.Foreground = "#111111"
	dark := theme.DefaultPalette()
	dark.Foreground = "#eeeeee"

	for _, palette := range []theme.Palette{light, dark, light} {
		opts := DefaultOptions(80)
		opts.Palette = palette
		if got := bodyForeground(t, Rows(stylesTestMessage(), opts)); got != palette.Foreground {
			t.Fatalf("body foreground = %q, want the palette foreground %q", got, palette.Foreground)
		}
	}
}

// TestMutedInformationUsesMutedText pins the four information roles that
// used to draw the raw muted color: timestamp, deleted, reply, and author
// meta. Nord's muted color misses 4.5:1, so a stylesheet that still uses
// Muted fails this.
func TestMutedInformationUsesMutedText(t *testing.T) {
	palette, ok := theme.ResolvePalette("nord", theme.Palette{})
	if !ok {
		t.Fatal("nord preset missing")
	}
	tokens := theme.For(palette)
	if tokens.MutedText == tokens.Muted {
		t.Fatal("nord fixture no longer separates MutedText from Muted")
	}

	now := time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)
	base := twitch.ChatMessage{
		Timestamp:   now,
		DisplayName: "alice",
		Type:        twitch.MessageTypeChat,
		Text:        "hello",
	}
	deleted := base
	deleted.Deleted = true
	reply := base
	reply.Reply = &twitch.Reply{ParentAuthor: "bob", ParentText: "hi"}

	opts := DefaultOptions(80)
	opts.Palette = palette
	opts.Layout = display.LayoutGrouped
	opts.Meta = AuthorMeta{Role: "mod", Now: now}

	checks := []struct {
		name string
		msg  twitch.ChatMessage
		kind FragmentKind
		text string
	}{
		{name: "timestamp", msg: base, kind: FragmentTimestamp},
		{name: "deleted", msg: deleted, kind: FragmentDeleted},
		{name: "reply", msg: reply, kind: FragmentReply},
		{name: "meta", msg: base, kind: FragmentText, text: "mod"},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			got := styledFragmentForeground(t, Rows(check.msg, opts), check.kind, check.text)
			if got != tokens.MutedText {
				t.Fatalf("foreground = %q, want MutedText %q (Muted is %q)", got, tokens.MutedText, tokens.Muted)
			}
		})
	}
}

func styledFragmentForeground(t *testing.T, rows []Row, kind FragmentKind, text string) string {
	t.Helper()
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind != kind {
				continue
			}
			if text != "" && !strings.Contains(fragment.Text, text) {
				continue
			}
			if fragment.Style.Foreground != "" {
				return fragment.Style.Foreground
			}
		}
	}
	t.Fatalf("no %s fragment containing %q", kind, text)
	return ""
}

func stylesTestMessage() twitch.ChatMessage {
	return twitch.ChatMessage{AuthorLogin: "viewer", Type: twitch.MessageTypeChat, Text: "hello"}
}

func bodyForeground(t *testing.T, rows []Row) string {
	t.Helper()
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if strings.HasSuffix(fragment.Text, "hello") {
				return fragment.Style.Foreground
			}
		}
	}
	t.Fatalf("no body fragment in %#v", rows)
	return ""
}
