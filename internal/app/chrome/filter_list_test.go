package chrome

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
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
			name:  "no placeholder leaves the prompt bare",
			view:  FilterListView{Count: "0 categories"},
			want:  flush(" ❯", "0 categories", width),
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
			want: " ❯ " + strings.Repeat("q", 36) + widget.Ellipsis,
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
					shown = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(shown, widget.PickerSelectedPrefix), "  "))
					if shown != label && shown != "" && !strings.HasSuffix(shown, widget.Ellipsis) {
						t.Fatalf("%dx%d: row %d label %q is neither whole nor cut with the ellipsis", width, height, i, shown)
					}
				}
			}
		}
	}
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
	if key := widget.Keycap("tab", tokens); !strings.HasSuffix(styled[1], widget.StyledText(key.Text, key.Foreground, key.Background, key.Bold)) {
		t.Errorf("row 1 does not end in the tab keycap: %q", styled[1])
	}
	if !strings.Contains(styled[0], widget.StyledText("2 commands", tokens.MutedText, tokens.SurfaceHi, false)) {
		t.Errorf("prompt row lacks the quiet count: %q", styled[0])
	}
}

func TestLabelWindowMatchesDrawnRows(t *testing.T) {
	labels := make([]string, 40)
	for i := range labels {
		labels[i] = fmt.Sprintf("entry-%02d", i)
	}
	for _, status := range []string{"", "loading"} {
		for height := 0; height <= 8; height++ {
			for _, selected := range []int{-1, 0, 7, 39, 60} {
				view := FilterListView{Query: "h", Status: status, Labels: labels, Selected: selected}
				start, end := view.LabelWindow(len(labels), height)
				sparse := FilterListView{Query: "h", Status: status, Labels: make([]string, len(labels)), Selected: selected}
				copy(sparse.Labels[start:end], labels[start:end])
				got, want := sparse.Rows(30, height), view.Rows(30, height)
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("status %q height %d selected %d: window [%d,%d) rows %q, want %q",
						status, height, selected, start, end, got.Lines, want.Lines)
				}
			}
		}
	}
}

func flush(left, right string, width int) string {
	return left + strings.Repeat(" ", width-termtext.Width(left)-termtext.Width(right)) + right
}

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
