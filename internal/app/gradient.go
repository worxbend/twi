package app

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/theme"
)

func gradientPhase(m shellModel, width int) int {
	if width <= 0 || m.motion.off() || m.frames.lastFrameAt.IsZero() {
		return 0
	}
	return int(m.frames.lastFrameAt.UnixMilli()/gradientPeriod(m).Milliseconds()) % width
}

// gradientEndColor keeps decorative gradients visible when a colorful theme
// intentionally reuses Accent for Success. Monochrome palettes remain solid
// so their absence of hue is preserved rather than silently colorized.
func gradientEndColor(m shellModel) string {
	return gradientEndFor(m.theme.Palette)
}

func gradientEndFor(p theme.Palette) string {
	if !strings.EqualFold(p.Accent, p.Success) {
		return p.Success
	}
	if !strings.EqualFold(p.Accent, p.Foreground) {
		return p.Warning
	}
	return p.Success
}

func gradientForegroundText(value, start, end, background string, phase int, bold bool) string {
	width := uniseg.StringWidth(value)
	if width <= 0 {
		return ""
	}
	colors := theme.SeamlessGradient(start, end, width)
	var builder strings.Builder
	cell := 0
	graphemes := uniseg.NewGraphemes(value)
	for graphemes.Next() {
		cluster := graphemes.Str()
		color := colors[(cell+phase)%len(colors)]
		builder.WriteString(lipgloss.NewStyle().
			Foreground(lipgloss.Color(color)).
			Background(lipgloss.Color(background)).
			Bold(bold).
			Render(cluster))
		cell += uniseg.StringWidth(cluster)
	}
	return builder.String()
}
