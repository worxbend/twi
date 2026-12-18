package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

const (
	// railGradientSteps is the fixed length of the message-rail gradients.
	railGradientSteps = 8
	// focusGradientSteps is the fixed length of the focused chrome and tab-pill gradients.
	focusGradientSteps = 12
)

// themeRails is the two 8-step rail gradients for one palette.
type themeRails struct {
	seamless, plain [railGradientSteps]string
}

// themeFocus is the precomputed 12-step focus and tab-pill gradients for one palette.
type themeFocus struct {
	colors, pillFG, paneRail [focusGradientSteps]string
}

// activeTheme is a palette plus the values derived from it.
// Palette is embedded so existing m.theme.Accent reads stay valid.
// Build one only with newActiveTheme, so tokens and gradients cannot lag the palette.
// A built theme is immutable, so every copy of the model shares one by pointer.
type activeTheme struct {
	theme.Palette
	tokens theme.Tokens
	rails  themeRails
	focus  themeFocus
}

func newActiveTheme(p theme.Palette) *activeTheme {
	tok, end := theme.For(p), gradientEndFor(p)
	var rails themeRails
	copy(rails.seamless[:], theme.SeamlessGradient(p.Accent, end, railGradientSteps))
	copy(rails.plain[:], theme.Gradient(p.Accent, end, railGradientSteps))
	var focus themeFocus
	copy(focus.colors[:], theme.SeamlessGradient(p.Accent, end, focusGradientSteps))
	for i, bg := range focus.colors {
		focus.pillFG[i] = theme.ContrastCorrectedForeground(tok.OnAccent, bg, tok.Text)
	}
	if paneEnd := widget.PaneGradientEnd(p, p.Accent); strings.EqualFold(paneEnd, end) {
		focus.paneRail = focus.colors
	} else {
		copy(focus.paneRail[:], theme.SeamlessGradient(p.Accent, paneEnd, focusGradientSteps))
	}
	return &activeTheme{Palette: p, tokens: tok, rails: rails, focus: focus}
}

// setTheme replaces the active palette and everything derived from it.
func setTheme(m *shellModel, p theme.Palette) {
	m.theme = newActiveTheme(p)
	invalidateChatViewports(m)
}
