package widget

import (
	"strings"

	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// messageBar is the accent bar down the left edge of every row of a chat
// message group, and the cell that separates it from the text.
const messageBar = "▎ "

// MessageGutterWidth returns the cells a chat row's accent bar takes at
// rowWidth: the bar and one space, or none on a row too narrow to spare them.
func MessageGutterWidth(rowWidth int) int {
	if rowWidth >= 12 {
		return 2
	}
	return 0
}

// CardColors are one chat message group's card: its accent bar and the
// surface every row of the group is drawn on.
type CardColors struct {
	Bar        string
	Background string
}

// Card tints are how far an authored chat card is pulled from the pane
// surface toward its author's identity color, on even and odd groups. They
// are small on purpose: the tint has to stay a background that message text
// remains readable on, while every card still stands out from the gap rows
// and makes a user's block recognizable.
const (
	cardTint    = 0.10
	cardTintOdd = 0.07
)

// CardTint is an authored chat group's card surface: surface pulled toward
// the author's identity color, a little less on odd groups so neighbouring
// cards differ.
func CardTint(surface, author string, odd bool) string {
	if odd {
		return theme.Mix(surface, author, cardTintOdd)
	}
	return theme.Mix(surface, author, cardTint)
}

// MessageCardRow draws one chat row on its group's card, exactly rowWidth
// cells: the accent bar, then row's fragments, all over the card surface.
// bold draws the bar bold, for a message still arriving.
func MessageCardRow(row render.Row, rowWidth int, colors CardColors, bold bool) string {
	gutter := MessageGutterWidth(rowWidth)
	content := TerminalRowString(row, max(rowWidth-gutter, 1), colors.Background)
	if gutter == 0 {
		return content
	}
	return StyledText(messageBar, colors.Bar, colors.Background, bold) + content
}

// MessageCardRuns is MessageCardRow for a row drawn from runs rather than
// rendered fragments, such as the theme preview's sample chat.
func MessageCardRuns(rowWidth int, colors CardColors, runs ...Run) string {
	gutter := MessageGutterWidth(rowWidth)
	content := RenderRuns(max(rowWidth-gutter, 0), colors.Background, runs...)
	if gutter == 0 {
		return content
	}
	return StyledText(messageBar, colors.Bar, colors.Background, false) + content
}

// TerminalRowString renders row to an exact-width terminal line with background
// applied to every fragment and trailing padding.
func TerminalRowString(row render.Row, width int, background string) string {
	if width <= 0 {
		return ""
	}
	cells := row.Width()
	if cells > width {
		return BackgroundStyledLine(termtext.Fit(row.Plain(), width), background)
	}
	out := row.TerminalStringWithBackground(background)
	if padding := width - cells; padding > 0 {
		out += BackgroundStyledLine(strings.Repeat(" ", padding), background)
	}
	return out
}

// BackgroundStyledLine wraps plain (non-ANSI) text in an explicit background
// style so it renders opaque instead of falling through to the terminal default.
func BackgroundStyledLine(text, background string) string {
	if text == "" || strings.TrimSpace(background) == "" {
		return text
	}
	return StyledText(text, "", background, false)
}

// RowInWindow reports whether index falls inside [start, start+count) and
// whether the caller has already collected count rows.
func RowInWindow(index, start, count, nRows int) (keep, done bool) {
	if index < start {
		return false, false
	}
	if count >= 0 && nRows >= count {
		return false, true
	}
	return true, false
}
