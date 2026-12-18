package app

import (
	"strings"

	"github.com/worxbend/twi/internal/theme"
)

// gradientFrame is the shared clock's gradient step: lastFrameAt divided
// by the gradient period, or 0 with motion off or before the first tick.
// chrome.GradientText takes it as a phase directly, as the colour index it
// computes is the same modulo any gradient length.
func gradientFrame(m shellModel) int {
	if m.motion.off() || m.frames.lastFrameAt.IsZero() {
		return 0
	}
	period := gradientPeriod(m).Milliseconds()
	if period <= 0 {
		return 0
	}
	return int(m.frames.lastFrameAt.UnixMilli() / period)
}

func gradientPhase(m shellModel, width int) int {
	if width <= 0 {
		return 0
	}
	return ((gradientFrame(m) % width) + width) % width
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
