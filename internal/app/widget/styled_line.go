package widget

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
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

// Ink is one foreground, background and weight with StyledText's SGR
// prefix formatted once, so a painter that draws many segments in a few
// styles does not format a style per segment. Build one with NewInk.
type Ink struct {
	prefix                 string
	foreground, background string
	bold                   bool
}

// NewInk formats the style StyledText draws foreground on background in.
func NewInk(foreground, background string, bold bool) Ink {
	prefix := strings.TrimSuffix(StyledText("", foreground, background, bold), ansi.ResetStyle)
	return Ink{prefix: prefix, foreground: foreground, background: background, bold: bold}
}

// Colors returns the foreground and background ink draws in.
func (i Ink) Colors() (foreground, background string) {
	return i.foreground, i.background
}

// WriteInk appends text in ink, cut to the cells left, drawing the bytes
// StyledText(text, ink's colors, ink's weight) would.
func (l *StyledLine) WriteInk(text string, ink Ink) {
	text, cells := fitSegment(text, l.Width-l.Used)
	switch {
	case text == "":
		return
	case strings.ContainsAny(text, "\n\r\t"):
		l.builder.WriteString(StyledText(text, ink.foreground, ink.background, ink.bold))
	case ink.prefix == "":
		l.builder.WriteString(text)
	default:
		l.builder.WriteString(ink.prefix)
		l.builder.WriteString(text)
		l.builder.WriteString(ansi.ResetStyle)
	}
	l.Used += cells
}

// Grow makes room for n more bytes, so a painter that knows about how long
// its line runs builds it in one allocation.
func (l *StyledLine) Grow(n int) {
	l.builder.Grow(n)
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
