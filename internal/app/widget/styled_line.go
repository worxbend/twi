package widget

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

// fitSegment cuts text to at most room cells the way
// termtext.Fit(text, min(termtext.Width(text), room)) does, in one grapheme
// walk, and reports the cells the result occupies. A wide cluster that does
// not fit leaves its cell blank, as Fit does. Text that takes no cells, or
// no room, is "".
func fitSegment(text string, room int) (string, int) {
	prefix, cells := termtext.TakeWithWidth(text, room)
	if len(prefix) < len(text) && cells < room {
		return prefix + strings.Repeat(" ", room-cells), room
	}
	if cells == 0 {
		return "", 0
	}
	return prefix, cells
}

// StyledLine builds one line from styled segments on Background, cutting the
// segment that reaches Width with fitSegment. Used counts the cells written
// by Write; WriteStyled text is not counted. Do not copy a StyledLine after
// the first write.
type StyledLine struct {
	Width      int
	Background string
	Used       int
	builder    strings.Builder
}

// Write appends text in foreground, bold when asked, cut to the cells left.
func (l *StyledLine) Write(text, foreground string, bold bool) {
	text, cells := fitSegment(text, l.Width-l.Used)
	if text == "" {
		return
	}
	l.builder.WriteString(StyledText(text, foreground, l.Background, bold))
	l.Used += cells
}

// WriteStyled appends already styled text, such as trailing padding, without
// counting its cells.
func (l *StyledLine) WriteStyled(styled string) {
	l.builder.WriteString(styled)
}

// String returns the line written so far.
func (l *StyledLine) String() string {
	return l.builder.String()
}
