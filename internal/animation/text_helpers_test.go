package animation

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

// textPlain returns the unstyled text of a frame, which is what the label
// occupies on screen.
func textPlain(cells []TextCell) string {
	var builder strings.Builder
	for _, cell := range cells {
		builder.WriteString(cell.Text)
	}
	return builder.String()
}

// textWidth returns the display width of a frame in terminal cells.
func textWidth(cells []TextCell) int {
	return termtext.Width(textPlain(cells))
}
