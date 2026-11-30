package app

import "github.com/worxbend/twi/internal/theme"

// railGradientSteps is the fixed length of the message-rail gradients.
// Both the shimmer and the neutral rail depend only on the palette, so they
// are stored here instead of being rebuilt for every visible row.
const railGradientSteps = 8

// themeRails is the two 8-step rail gradients for one palette.
type themeRails struct {
	seamless [railGradientSteps]string
	plain    [railGradientSteps]string
}

// activeTheme is a palette plus the values derived from it.
// Palette is embedded so existing m.theme.Accent reads stay valid.
// Build one only with newActiveTheme, so tokens and rails cannot lag the palette.
type activeTheme struct {
	theme.Palette
	tokens theme.Tokens
	rails  themeRails
}

func newActiveTheme(p theme.Palette) activeTheme {
	end := gradientEndFor(p)
	var rails themeRails
	copy(rails.seamless[:], theme.SeamlessGradient(p.Accent, end, railGradientSteps))
	copy(rails.plain[:], theme.Gradient(p.Accent, end, railGradientSteps))
	return activeTheme{
		Palette: p,
		tokens:  theme.For(p),
		rails:   rails,
	}
}

// setTheme replaces the active palette and everything derived from it.
func (m *shellModel) setTheme(p theme.Palette) {
	m.theme = newActiveTheme(p)
	invalidateChatViewports(m)
}
