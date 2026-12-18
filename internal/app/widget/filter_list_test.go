package widget

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestFilterListPromptRowShowsTheQueryOrPlaceholderAndTheCount(t *testing.T) {
	const width = 40
	tests := []struct {
		name        string
		view        FilterListView
		want        string
		count       string
		placeholder bool
	}{
		{
			name:        "empty query shows the placeholder",
			view:        FilterListView{Placeholder: "search commands", Count: "3 commands"},
			want:        flush(" ❯ search commands", "3 commands", width),
			count:       "3 commands",
			placeholder: true,
		},
		{
			name:  "typed query replaces it",
			view:  FilterListView{Query: "fi", Placeholder: "search commands", Count: "1 command"},
			want:  flush(" ❯ fi", "1 command", width),
			count: "1 command",
		},
		{
			name: "no placeholder leaves the prompt bare",
			view: FilterListView{Count: "0 categories"},
			want: flush(" ❯", "0 categories", width),
			// A bare prompt still counts.
			count: "0 categories",
		},
		{
			name: "a long query drops the count",
			view: FilterListView{Query: strings.Repeat("q", 30), Count: "12 commands"},
			want: " ❯ " + strings.Repeat("q", 30) + strings.Repeat(" ", 7),
		},
		{
			name: "a query past the row is cut",
			view: FilterListView{Query: strings.Repeat("q", 50)},
			want: " ❯ " + strings.Repeat("q", 36) + Ellipsis,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := tt.view.Rows(width, 1)
			if got := rows.Lines[0]; got != tt.want {
				t.Fatalf("prompt row = %q, want %q", got, tt.want)
			}
			if rows.Count != tt.count || rows.Placeholder != tt.placeholder {
				t.Fatalf("Count, Placeholder = %q, %v; want %q, %v", rows.Count, rows.Placeholder, tt.count, tt.placeholder)
			}
		})
	}
}

func TestFilterListAsidesLineUpFlushRight(t *testing.T) {
	const width = 40
	view := FilterListView{
		Labels: []string{"Quit", "Switch to #alpha", "Reply to selected message"},
		Keys:   []string{"q / ctrl+c", "", "r"},
		Tags:   []string{"", "active", "reply"},
	}
	rows := view.Rows(width, 4)
	want := []string{
		flush("> Quit", " q / ctrl+c ", width),
		flush("  Switch to #alpha", "active", width),
		flush("  Reply to selected message", "reply  r ", width),
	}
	for i, line := range want {
		if got := rows.Lines[i+1]; got != line {
			t.Errorf("row %d = %q, want %q", i+1, got, line)
		}
	}
	if got, want := rows.Asides[3], (FilterListAside{Tag: "reply", Key: "r"}); got != want {
		t.Errorf("row 3 aside = %+v, want %+v", got, want)
	}
	if got := rows.Asides[0]; got != (FilterListAside{}) {
		t.Errorf("prompt row has an aside: %+v", got)
	}
}

// TestFilterListRowsStayExactAtEveryWidth sweeps narrow overlays: each row
// is exactly the width, a label is whole or ends with the ellipsis, and an
// aside is drawn whole or not at all, the tag given up before the keycap.
func TestFilterListRowsStayExactAtEveryWidth(t *testing.T) {
	view := FilterListView{
		Query: "focus", Placeholder: "search commands", Count: "3 commands", Status: "loading...",
		Labels:   []string{"Focus composer", "Toggle the activity column", "Switch to #alpha"},
		Keys:     []string{"tab", "space a", ""},
		Tags:     []string{"", "on", "active"},
		Selected: 1,
	}
	for width := 0; width <= 60; width++ {
		for height := 0; height <= 6; height++ {
			rows := view.Rows(width, height)
			if len(rows.Lines) != max(height, 0) {
				t.Fatalf("%dx%d: %d rows", width, height, len(rows.Lines))
			}
			for i, line := range rows.Lines {
				if got := termtext.Width(line); got != width {
					t.Fatalf("%dx%d: row %d is %d cells: %q", width, height, i, got, line)
				}
				if i == 0 || i == rows.StatusRow || i >= len(rows.Asides) {
					continue
				}
				aside := rows.Asides[i]
				for index, label := range view.Labels {
					if !strings.Contains(line, label[:4]) {
						continue
					}
					if aside.Key != "" && aside.Key != view.Keys[index] || aside.Tag != "" && aside.Tag != view.Tags[index] {
						t.Fatalf("%dx%d: row %d aside %+v is not entry %d's", width, height, i, aside, index)
					}
					if aside.Tag != "" && aside.Key == "" && view.Keys[index] != "" {
						t.Fatalf("%dx%d: row %d kept the tag over the keycap: %q", width, height, i, line)
					}
					shown := strings.TrimSuffix(line, asideText(aside))
					shown = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(shown, PickerSelectedPrefix), "  "))
					if shown != label && shown != "" && !strings.HasSuffix(shown, Ellipsis) {
						t.Fatalf("%dx%d: row %d label %q is neither whole nor cut with the ellipsis", width, height, i, shown)
					}
				}
			}
		}
	}
}

// flush is left and right on one row width cells wide.
func flush(left, right string, width int) string {
	return left + strings.Repeat(" ", width-termtext.Width(left)-termtext.Width(right)) + right
}

// asideText is the aside as Rows draws it at the end of a line.
func asideText(a FilterListAside) string {
	text := a.Tag
	if a.Tag != "" && a.Key != "" {
		text += " "
	}
	if a.Key != "" {
		text += " " + a.Key + " "
	}
	return text
}

func TestStylePickerLinesDrawsAsidesAndCountExactWidth(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	view := FilterListView{
		Placeholder: "search commands", Count: "2 commands",
		Labels: []string{"Focus composer", "Switch to #alpha"},
		Keys:   []string{"tab", ""},
		Tags:   []string{"", "active"},
	}
	const width = 36
	rows := view.Rows(width, 3)
	styled := StylePickerLines(tokens, rows, width)
	for i, line := range styled {
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf("styled row %d is %d cells: %q", i, got, line)
		}
		if plain := ansi.Strip(line); plain != rows.Lines[i] {
			t.Fatalf("styled row %d reads %q, want %q", i, plain, rows.Lines[i])
		}
	}
	if key := Keycap("tab", tokens); !strings.HasSuffix(styled[1], StyledText(key.Text, key.Foreground, key.Background, key.Bold)) {
		t.Errorf("row 1 does not end in the tab keycap: %q", styled[1])
	}
	if !strings.Contains(styled[0], StyledText("2 commands", tokens.MutedText, tokens.SurfaceHi, false)) {
		t.Errorf("prompt row lacks the quiet count: %q", styled[0])
	}
}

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
