package widget

import (
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestFieldRowsAlignKeysAndHangWrappedValues(t *testing.T) {
	fields := []Field{{Key: "Title", Value: "a title long enough to wrap twice here"}, {Key: "Category", Value: "Just Chatting"}}
	const width = 26 // a 12-cell key column leaves 14 for values
	rows := FieldRows(fields, 1, width)
	want := []FormLine{
		{Key: "  Title     ", Text: "a title long"},
		{Key: "            ", Text: "enough to wrap"},
		{Key: "            ", Text: "twice here"},
		{Key: "> Category  ", Text: "Just Chatting", Kind: FormSelected},
	}
	if len(rows) != len(want) {
		t.Fatalf("FieldRows = %+v, want %+v", rows, want)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, rows[i], want[i])
		}
	}
	// Read-only tables trade the marker column for a one-cell margin, and a
	// word wider than the value column breaks across rows.
	readOnly := FieldRows([]Field{{Key: "tags", Value: strings.Repeat("x", 30)}}, -1, 20)
	if readOnly[0].Key != " tags  " || readOnly[0].Text != strings.Repeat("x", 13) || len(readOnly) != 3 {
		t.Errorf("read-only rows = %+v", readOnly)
	}
}

func TestStyleFormLinesDrawsAKeyQuietAndItsValueInBodyText(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	const width = 30
	lines := PadFormLines(FieldRows([]Field{{Key: "author", Value: "nova"}}, -1, width), width, 1)
	got := StyleFormLines(tokens, lines, width)[0]
	want := RenderRuns(width, tokens.Surface,
		Run{Text: " author  ", Foreground: tokens.MutedText},
		Run{Text: termtext.Fit("nova", width-9), Foreground: tokens.Text},
	)
	if got != want {
		t.Fatalf("field row = %q, want %q", got, want)
	}
}

func TestEmoteSourceTagNamesKnownSources(t *testing.T) {
	for _, tt := range []struct {
		source  assets.EmoteSource
		channel string
		want    string
	}{
		{assets.EmoteSourceGlobal, "alpha", "global"},
		{assets.EmoteSourceChannel, "alpha", "#alpha"},
		{assets.EmoteSourceChannel, "", "channel"},
		{assets.EmoteSourceEmoji, "alpha", "emoji"},
		{"", "alpha", ""},
	} {
		if got := EmoteSourceTag(tt.source, tt.channel); got != tt.want {
			t.Errorf("EmoteSourceTag(%q, %q) = %q, want %q", tt.source, tt.channel, got, tt.want)
		}
	}
}

func TestCardTintPullsTheSurfaceTowardTheAuthor(t *testing.T) {
	const surface, author = "#202020", "#ff0000"
	if got, want := CardTint(surface, author, false), theme.Mix(surface, author, 0.10); got != want {
		t.Errorf("even card tint = %s, want %s", got, want)
	}
	if got, want := CardTint(surface, author, true), theme.Mix(surface, author, 0.07); got != want {
		t.Errorf("odd card tint = %s, want %s", got, want)
	}
}
