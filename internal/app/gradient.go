package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func gradientPhase(m shellModel, width int) int {
	if width <= 0 || m.motion.off() || m.frames.lastFrameAt.IsZero() {
		return 0
	}
	period := gradientPeriod(m).Milliseconds()
	if period <= 0 {
		return 0
	}
	idx := m.frames.lastFrameAt.UnixMilli() / period
	w := int64(width)
	return int(((idx % w) + w) % w)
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

type gradientStyle struct {
	start, end, background string
	phase                  int
	bold                   bool
}

func gradientForegroundText(value string, style gradientStyle) string {
	width := termtext.Width(value)
	if width <= 0 {
		return ""
	}
	colors := theme.SeamlessGradient(style.start, style.end, width)
	if len(colors) == 0 {
		return value
	}
	var builder strings.Builder
	cell, n := 0, len(colors)
	for cluster, clusterWidth := range termtext.Clusters(value) {
		color := colors[((cell+style.phase)%n+n)%n]
		builder.WriteString(widget.StyledText(cluster, color, style.background, style.bold))
		cell += clusterWidth
	}
	return builder.String()
}
