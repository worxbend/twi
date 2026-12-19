package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

const (
	// railGradientSteps is the fixed length of the message-rail gradients.
	railGradientSteps = 8
	// focusGradientSteps is the fixed length of the focused chrome gradients.
	focusGradientSteps = 12
)

// themeRails is the two 8-step rail gradients for one palette, and the
// neutral card surfaces of an authorless message group: the raised surface
// on even groups, halfway to it on odd ones.
type themeRails struct {
	seamless, plain [railGradientSteps]string
	neutralCards    [2]string
}

// themeFocus is the precomputed 12-step focus gradients for one palette,
// and pillFG, the active tab pill's text: the page background when it reads
// on Accent, else the readable on-accent token.
type themeFocus struct {
	colors, paneRail [focusGradientSteps]string
	pillFG           string
}

// activeTheme is a palette plus the values derived from it, the activity
// and sidebar row styles and the frame's canvas ink among them.
// Palette is embedded so existing m.theme.Accent reads stay valid.
// Build one only with newActiveTheme, so tokens and gradients cannot lag the palette.
// A built theme is immutable, so every copy of the model shares one by pointer.
type activeTheme struct {
	theme.Palette
	tokens   theme.Tokens
	rails    themeRails
	focus    themeFocus
	activity widget.ActivityInks
	sidebar  chrome.SidebarInks
	canvas   chrome.CanvasInk
}

func newActiveTheme(p theme.Palette) *activeTheme {
	tok, end := theme.For(p), chrome.GradientEndFor(p)
	var rails themeRails
	copy(rails.seamless[:], theme.SeamlessGradient(p.Accent, end, railGradientSteps))
	copy(rails.plain[:], theme.Gradient(p.Accent, end, railGradientSteps))
	rails.neutralCards = [2]string{tok.SurfaceHi, theme.Mix(p.Surface, tok.SurfaceHi, 0.5)}
	var focus themeFocus
	copy(focus.colors[:], theme.SeamlessGradient(p.Accent, end, focusGradientSteps))
	focus.pillFG = theme.ContrastCorrectedForeground(p.Background, p.Accent, tok.OnAccent)
	if paneEnd := chrome.PaneGradientEnd(p, p.Accent); strings.EqualFold(paneEnd, end) {
		focus.paneRail = focus.colors
	} else {
		copy(focus.paneRail[:], theme.SeamlessGradient(p.Accent, paneEnd, focusGradientSteps))
	}
	return &activeTheme{
		Palette: p, tokens: tok, rails: rails, focus: focus,
		activity: widget.NewActivityInks(&tok), sidebar: chrome.NewSidebarInks(&tok, focus.pillFG),
		canvas: chrome.NewCanvasInk(p.Foreground, tok.Canvas),
	}
}

// tokens returns the semantic token set stored for the active palette.
// newActiveTheme fills it, so a frame does not derive the set again.
func tokens(m shellModel) theme.Tokens {
	return m.theme.tokens
}

// setTheme replaces the active palette and everything derived from it.
func setTheme(m *shellModel, p theme.Palette) {
	m.theme = newActiveTheme(p)
	invalidateChatViewports(m)
}
