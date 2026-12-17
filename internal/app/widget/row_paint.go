package widget

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
)

// GroupHeaderStyle carries the theme colors for a chat message group rule/header.
type GroupHeaderStyle struct {
	Color      string
	Background string
	Border     string
	Surface    string
}

// MessageGutterWidth returns the left gutter cell width reserved for a chat
// message's rail and icon at rowWidth.
func MessageGutterWidth(rowWidth int) int {
	switch {
	case rowWidth >= 24:
		return 4
	case rowWidth >= 12:
		return 2
	default:
		return 0
	}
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
	return lipgloss.NewStyle().Background(lipgloss.Color(background)).Render(text)
}

// MessageGroupPlainRule draws the bare horizontal rule separating message
// groups. A row with no cells draws nothing.
func MessageGroupPlainRule(border, surface string, rowWidth int) string {
	if rowWidth <= 0 {
		return ""
	}
	line := strings.Repeat("─", rowWidth)
	if rowWidth >= 5 {
		line = "  " + strings.Repeat("─", rowWidth-4) + "  "
	}
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color(border)).
		Background(lipgloss.Color(surface)).
		Render(line)
}

// MessageGroupHeader draws the rounded top border naming a message group's author.
func MessageGroupHeader(label string, style GroupHeaderStyle, rowWidth int) string {
	leftWidth := MessageGutterWidth(rowWidth)
	if leftWidth < 2 {
		return MessageGroupPlainRule(style.Border, style.Surface, rowWidth)
	}
	left := "╭" + strings.Repeat("─", leftWidth-1)
	const rightCap = "╮"
	fixed := leftWidth + 3
	if rowWidth < fixed {
		return MessageGroupPlainRule(style.Border, style.Surface, rowWidth)
	}
	name := termtext.Fit(label, rowWidth-fixed)
	fillWidth := rowWidth - fixed - termtext.Width(name)
	rule := lipgloss.NewStyle().Foreground(lipgloss.Color(style.Border)).Background(lipgloss.Color(style.Background))
	title := lipgloss.NewStyle().Foreground(lipgloss.Color(style.Color)).Background(lipgloss.Color(style.Background)).Bold(true)
	right := " " + rightCap
	if fillWidth > 0 {
		right = strings.Repeat("─", fillWidth) + right
	}
	return rule.Render(left+" ") + title.Render(name) + rule.Render(right)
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

// RunsNeedLipglossWidth reports whether any run contains Unicode modifiers or
// ANSI escapes where uniseg and lipgloss cell widths can diverge.
func RunsNeedLipglossWidth(runs []Run) bool {
	for _, r := range runs {
		if strings.ContainsAny(r.Text, "\uFE0E\uFE0F\u20E3\u200D\x1b") {
			return true
		}
	}
	return false
}
