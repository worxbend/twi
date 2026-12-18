package chrome

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/termtext"
)

// TestPaneTitleDropsTrailingPartsWhole narrows a frame under a title of
// three parts: the title loses its last part whole, then the next, and is
// cut with the ellipsis only once its first part alone does not fit. The
// row stays exactly the frame's width.
func TestPaneTitleDropsTrailingPartsWhole(t *testing.T) {
	cases := []struct {
		width int
		want  string
	}{
		{width: 40, want: "╭─ ▤ Chat · #alpha · 6 chatters ───────╮"},
		{width: 33, want: "╭─ ▤ Chat · #alpha · 6 chatters ╮"},
		{width: 32, want: "╭─ ▤ Chat · #alpha ────────────╮"},
		{width: 20, want: "╭─ ▤ Chat · #alpha ╮"},
		{width: 19, want: "╭─ ▤ Chat ────────╮"},
		{width: 8, want: "╭─ ▤… ─╮"},
	}
	for _, c := range cases {
		line := ansi.Strip(PaneTitleLine(PaneTitle{Icon: "▤", Title: "Chat · #alpha · 6 chatters", Width: c.width}))
		if line != c.want {
			t.Errorf("width %d: title row = %q, want %q", c.width, line, c.want)
		}
		if got := termtext.Width(line); got != c.width {
			t.Errorf("width %d: title row is %d cells", c.width, got)
		}
	}
}
