package render

import (
	"strings"
	"testing"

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
