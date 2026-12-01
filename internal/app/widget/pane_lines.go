package widget

import "github.com/worxbend/twi/internal/termtext"

// padPaneLines fits lines to a pane exactly height rows tall and width cells
// wide, padding with blanks and truncating any overflow.
//
// Panes are drawn into a fixed rectangle, so a short list has to be filled out
// rather than left ragged -- otherwise whatever was on screen before shows
// through the gap.
func PadPaneLines(lines []string, width, height int) []string {
	out := make([]string, 0, height)
	for i := range height {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, termtext.Fit(line, width))
	}
	return out
}
