package chrome

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
)

// Rounded pane frame glyphs. widget.RenderPaneBody draws the sides and the
// bottom row with the same set.
const (
	frameTopLeft    = "╭"
	frameTopRight   = "╮"
	frameHorizontal = "─"
	frameVertical   = "│"
)

// PaneTitle is a pane's top border row, which carries its title so the
// title costs no row of its own.
type PaneTitle struct {
	Icon, Title string
	Width       int
	// Rail colors the left corner, Frame the rest of the border, and Canvas
	// is the background behind the row.
	Rail, Frame, Canvas string
	// Accent colors the label of an unfocused pane. A focused pane draws
	// its label along Gradient instead.
	Accent   string
	Focused  bool
	Gradient Gradient
}

// titlePartSeparator separates the parts of a pane title, as in
// "Chat · #alpha · 6 chatters".
const titlePartSeparator = " · "

// PaneTitleLine draws t exactly t.Width cells wide: "╭─ icon title ───╮".
// A title too long for the frame leaves out its trailing parts whole, the
// last first, and a first part still too long ends in Ellipsis.
func PaneTitleLine(t PaneTitle) string {
	if t.Width <= 0 {
		return ""
	}
	if t.Width == 1 {
		return widget.StyledText(frameVertical, t.Rail, t.Canvas, true)
	}
	innerWidth := t.Width - 2
	label := strings.TrimSpace(strings.TrimSpace(t.Icon) + " " + strings.TrimSpace(t.Title))
	label = fitTitle(label, max(innerWidth-3, 0))
	prefix := frameHorizontal + " "
	if label == "" || innerWidth < 3 {
		prefix = ""
	}
	labelText := termtext.Take(prefix+label+" ", innerWidth)
	labelWidth := termtext.Width(labelText)
	remainder := strings.Repeat(frameHorizontal, max(innerWidth-labelWidth, 0))

	left := widget.StyledText(frameTopLeft, t.Rail, t.Canvas, true)
	styledLabel := widget.StyledText(labelText, t.Accent, t.Canvas, true)
	if t.Focused {
		styledLabel = GradientText(labelText, t.Gradient)
	}
	return left + styledLabel + widget.StyledText(remainder+frameTopRight, t.Frame, t.Canvas, false)
}

// fitTitle fits label into cells: while it is too wide it leaves out its
// last " · " part whole ("Channels · 3" becomes "Channels"), and what is
// left is cut with Ellipsis only when its first part alone does not fit.
func fitTitle(label string, cells int) string {
	for termtext.Width(label) > cells {
		at := strings.LastIndex(label, titlePartSeparator)
		if at < 0 {
			break
		}
		label = label[:at]
	}
	return widget.Cut(label, cells)
}
