package chrome

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
)

// CanvasInk is the frame foreground and background applied to every cell,
// and the SGR lipgloss wraps one line in them with: prefix and suffix, and
// gutter, one blank cell in it. ok is false when lipgloss draws none.
type CanvasInk struct {
	fg, bg                 string
	prefix, suffix, gutter string
	ok                     bool
}

// NewCanvasInk formats the SGR once per palette, so no frame asks lipgloss
// for it again.
func NewCanvasInk(fg, bg string) CanvasInk {
	ink := CanvasInk{fg: fg, bg: bg}
	if fg == "" || bg == "" {
		return ink
	}
	sentinel := lipgloss.NewStyle().Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render("\x00")
	if prefix, suffix, ok := strings.Cut(sentinel, "\x00"); ok {
		ink.prefix, ink.suffix, ink.gutter, ink.ok = prefix, suffix, prefix+" "+suffix, true
	}
	return ink
}

// GutterCell returns one blank cell painted in the canvas ink, or empty when
// the ink has no SGR.
func (ink CanvasInk) GutterCell() string {
	if !ink.ok {
		return ""
	}
	return ink.gutter
}

// PaintCanvas applies the frame foreground and background. An already-sized
// frame only needs that SGR around each line, far cheaper than Lip Gloss
// walking every cell; any other frame is clipped first, never wrapped.
func PaintCanvas(content string, width, height int, ink CanvasInk) string {
	if painted, ok := paintSizedCanvas(content, width, height, ink); ok {
		return painted
	}
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Background(lipgloss.Color(ink.bg)).
		Foreground(lipgloss.Color(ink.fg)).
		Render(widget.ClipBlock(content, width, height))
}

func paintSizedCanvas(content string, width, height int, ink CanvasInk) (string, bool) {
	if height <= 0 || width <= 0 || !ink.ok {
		return "", false
	}
	prefix, suffix := ink.prefix, ink.suffix
	// The fallback pads lines narrower than width and clips wider ones.
	lines := 0
	for line := range strings.SplitSeq(content, "\n") {
		lines++
		if lines > height || ansi.StringWidth(line) != width {
			return "", false
		}
	}
	if lines != height {
		return "", false
	}
	var b strings.Builder
	extra := len(prefix) + len(suffix)
	b.Grow(len(content) + height*extra + height)
	for line := range strings.SplitSeq(content, "\n") {
		// Every line is width > 0 cells, so only the first finds b empty.
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteString(suffix)
	}
	return b.String(), true
}
