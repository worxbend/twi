package widget

import (
	"fmt"
	"strings"
	"testing"
	"unsafe"

	"github.com/worxbend/twi/internal/termtext"
)

func testPaneStyle(width, height, padding int) PaneBodyStyle {
	return PaneBodyStyle{
		Width: width, ContentHeight: height, Padding: padding,
		FG: "#F2EDE4", Surface: "#16121E", CanvasBG: "#0B0910",
		RailColor: "#FF6B9D", FrameColor: "#3A3346",
	}
}

func TestMessageGroupPlainRuleWithoutCellsDrawsNothing(t *testing.T) {
	for _, width := range []int{0, -1, -40} {
		if got := MessageGroupPlainRule("#3A3346", "#16121E", width); got != "" {
			t.Fatalf("MessageGroupPlainRule(width %d) = %q, want empty", width, got)
		}
		style := GroupHeaderStyle{Color: "#FFFFFF", Background: "#000000", Border: "#3A3346", Surface: "#16121E"}
		if got := MessageGroupHeader("alice", style, width); got != "" {
			t.Fatalf("MessageGroupHeader(width %d) = %q, want empty", width, got)
		}
	}
}

func TestRenderPaneBodyFastRejectsImpossibleFrames(t *testing.T) {
	cases := []struct {
		name  string
		style PaneBodyStyle
	}{
		{"negative padding", testPaneStyle(4, 1, -3)},
		{"no inner width", testPaneStyle(2, 1, 0)},
		{"negative width", testPaneStyle(-6, 1, -5)},
		{"padding eats the content", testPaneStyle(8, 1, 3)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := strings.Repeat("x", max(tc.style.Width-2-2*tc.style.Padding, 0))
			if got, ok := RenderPaneBodyFast(content, tc.style); ok || got != "" {
				t.Fatalf("RenderPaneBodyFast = (%q, %v), want (\"\", false)", got, ok)
			}
		})
	}
}

func TestRenderPaneBodyFastEmptyLinesMatchLipgloss(t *testing.T) {
	for _, padding := range []int{0, 1, 2} {
		width := 16
		full := strings.Repeat("x", width-2-2*padding)
		for _, content := range []string{"", "\n", full + "\n\n" + full, "\n" + full, full + "\n"} {
			height := strings.Count(content, "\n") + 1
			name := fmt.Sprintf("padding %d %q", padding, content)
			style := testPaneStyle(width, height, padding)
			got, ok := RenderPaneBodyFast(content, style)
			if !ok {
				t.Fatalf("%s: fast path declined", name)
			}
			if want := RenderPaneBodyLipgloss(content, style); got != want {
				t.Fatalf("%s: fast path differs from Lip Gloss\ngot  %q\nwant %q", name, got, want)
			}
		}
	}
}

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

func TestLabelWindowMatchesDrawnRows(t *testing.T) {
	labels := make([]string, 40)
	for i := range labels {
		labels[i] = fmt.Sprintf("entry-%02d", i)
	}
	for _, status := range []string{"", "loading"} {
		for height := 0; height <= 8; height++ {
			for _, selected := range []int{-1, 0, 7, 39, 60} {
				view := FilterListView{Header: "h", Status: status, Labels: labels, Selected: selected}
				start, end := view.LabelWindow(len(labels), height)
				sparse := FilterListView{Header: "h", Status: status, Labels: make([]string, len(labels)), Selected: selected}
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
