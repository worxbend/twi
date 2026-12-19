package widget

import (
	"testing"
	"unsafe"

	"github.com/worxbend/twi/internal/termtext"
)

func TestPadRowsSharesOneBlank(t *testing.T) {
	rows := PadRows([]string{"ab"}, 4, 4)
	if len(rows) != 4 || rows[0] != "ab" || rows[1] != "    " || rows[3] != "    " {
		t.Fatalf("PadRows = %q, want ab then three 4-cell blanks", rows)
	}
	if unsafe.StringData(rows[1]) != unsafe.StringData(rows[3]) {
		t.Fatal("PadRows built a blank per row, want one shared blank")
	}
	long := []string{"a", "b", "c"}
	if got := PadRows(long, 1, 2); len(got) != 3 {
		t.Fatalf("PadRows on a longer list = %q, want it unchanged", got)
	}
}

// TestFitSegmentMatchesFitAtSegmentWidth pins fitSegment to the two-walk
// expression it replaces in the sidebar, activity and theme rows.
func TestFitSegmentMatchesFitAtSegmentWidth(t *testing.T) {
	family := "\U0001F468\u200d\U0001F469\u200d\U0001F467"
	for _, text := range []string{"", " ", "hello", " #日本語", "a" + family + "b", "\u200d", "\u200d😀😀", "e\u0301x"} {
		for room := -2; room <= termtext.Width(text)+2; room++ {
			want := termtext.Fit(text, min(termtext.Width(text), max(room, 0)))
			got, cells := fitSegment(text, room)
			if got != want || cells != termtext.Width(want) {
				t.Fatalf("fitSegment(%q, %d) = (%q, %d), want (%q, %d)", text, room, got, cells, want, termtext.Width(want))
			}
		}
	}
}

func TestStyledLineStopsAtWidth(t *testing.T) {
	line := StyledLine{Width: 5, Background: "#16121E"}
	line.Write("ab", "#FFFFFF", false)
	line.Write("日本", "#FFFFFF", true)
	line.Write("never", "#FFFFFF", false)
	if line.Used != 5 {
		t.Fatalf("Used = %d, want 5", line.Used)
	}
	line.WriteStyled("!")
	want := StyledText("ab", "#FFFFFF", "#16121E", false) + StyledText("日 ", "#FFFFFF", "#16121E", true) + "!"
	if got := line.String(); got != want {
		t.Fatalf("StyledLine = %q, want %q", got, want)
	}
}
