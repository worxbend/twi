package render

import (
	"strings"
	"testing"
)

// TestWriteFragmentMatchesLipgloss holds writeFragment to renderFragment,
// the lipgloss.Style.Render it stands in for, byte for byte: every mix of
// bold, italic, strikethrough and either color, in either hex case, short
// hex and named colors, over plain, wide, empty, multi-line and tabbed
// text, and fixed-width fragments lipgloss fits with an ellipsis.
func TestWriteFragmentMatchesLipgloss(t *testing.T) {
	colors := []string{"", "#F2EDE4", "#16121e", "#000000", "#fff", "#00Ff7F", "1", "#12345g"}
	texts := []string{"hello", "視聴者 😀", "", " padded ", "two\nlines", "tab\there", "cr\rlf"}
	fast := 0
	for _, fg := range colors {
		for _, bg := range colors {
			for flags := range 8 {
				style := FragmentStyle{Foreground: fg, Background: bg, Bold: flags&1 != 0, Italic: flags&2 != 0, Strikethrough: flags&4 != 0}
				for _, text := range texts {
					for _, width := range []int{0, 3} {
						fragment := Fragment{Kind: FragmentText, Text: text, Style: style, WidthCells: width}
						var b strings.Builder
						writeFragment(&b, fragment)
						if got, want := b.String(), renderFragment(fragment); got != want {
							t.Fatalf("writeFragment(%+v) = %q, lipgloss %q", fragment, got, want)
						}
						if _, ok := appendSGR(nil, style); ok {
							fast++
						}
					}
				}
			}
		}
	}
	if fast == 0 {
		t.Fatal("no fragment took the direct SGR path")
	}
}
