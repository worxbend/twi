package widget

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/render"
)

// TestMessageCardRowDrawsExactWidthWithBar pins the chat card row: exactly
// rowWidth cells at every width, the accent bar and one space ahead of the
// text from 12 cells, and no bar on a row too narrow to spare it. The bar
// and the text share the card surface, so the card has no box edges.
func TestMessageCardRowDrawsExactWidthWithBar(t *testing.T) {
	row := render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "hello chat"}}}
	colors := CardColors{Bar: "#ff6b9d", Background: "#16121e"}
	for width := 1; width <= 60; width++ {
		line := MessageCardRow(row, width, colors, false)
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf("width %d: drew %d cells: %q", width, got, ansi.Strip(line))
		}
		plain := ansi.Strip(line)
		wantBar := width >= 12
		if strings.HasPrefix(plain, messageBar) != wantBar {
			t.Fatalf("width %d: bar drawn = %v, want %v: %q", width, !wantBar, wantBar, plain)
		}
		if strings.ContainsAny(plain, "╭╮╰╯│─") {
			t.Fatalf("width %d: card row draws a box edge: %q", width, plain)
		}
	}
	if line := MessageCardRow(row, 40, colors, false); !strings.Contains(line, "38;2;255;107;157") {
		t.Fatalf("bar is not drawn in the bar color: %q", line)
	}
}
