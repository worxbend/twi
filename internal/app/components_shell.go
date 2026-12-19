package app

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

// tokens returns the semantic token set stored for the active palette.
// newActiveTheme fills it, so a frame does not derive the set again.
func tokens(m shellModel) theme.Tokens {
	return m.theme.tokens
}

// progressBarGlyphs are the sub-cell fill steps, from one eighth to full.
// They are Block Elements (BMP, single width), so column math stays exact.
var progressBarGlyphs = []string{"▏", "▎", "▍", "▌", "▋", "▊", "▉"}

const progressFullGlyph = "█"

// progressBar renders a width-cell meter on background: a gradient fill that
// advances in eighth-cell steps over a dim track. phase rotates the gradient
// with the shared frame clock; callers pass 0 when animation is off, which
// renders the solid accent end of the gradient.
func progressBar(m shellModel, width int, fraction float64, background string, phase int) string {
	if width <= 0 {
		return ""
	}
	tokens := tokens(m)
	fraction = widget.ClampFraction(fraction)
	colors := theme.SeamlessGradient(tokens.Accent, chrome.GradientEndFor(m.theme.Palette), width*2)
	if len(colors) == 0 {
		colors = []string{tokens.Accent}
	}

	eighths := int(fraction * float64(width*8))
	fullCells := eighths / 8
	partial := eighths % 8

	var builder strings.Builder
	for cell := range width {
		glyph := " "
		foreground := tokens.Faint
		cellBackground := tokens.Track
		switch {
		case cell < fullCells:
			glyph = progressFullGlyph
			foreground = colors[(cell+phase)%len(colors)]
			cellBackground = background
		case cell == fullCells && partial > 0:
			glyph = progressBarGlyphs[partial-1]
			foreground = colors[(cell+phase)%len(colors)]
			cellBackground = tokens.Track
		}
		builder.WriteString(lipgloss.NewStyle().
			Foreground(lipgloss.Color(foreground)).
			Background(lipgloss.Color(cellBackground)).
			Bold(glyph != " ").
			Render(glyph))
	}
	return builder.String()
}
