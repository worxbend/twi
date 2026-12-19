package app

import "github.com/worxbend/twi/internal/app/chrome"

// frameAccent is the colour of a pane frame. Status colours stay on state.
func (m shellModel) frameAccent() string { return m.theme.Accent }

func canvasBackground(m shellModel) string {
	return tokens(m).Canvas
}

func paneLook(m shellModel) chrome.PaneLook {
	return chrome.PaneLook{
		Palette:       m.theme.Palette,
		Border:        m.theme.tokens.Border,
		Canvas:        canvasBackground(m),
		FocusRail:     m.theme.focus.paneRail[:],
		FocusPhase:    gradientPhase(m, focusGradientSteps),
		GradientFrame: gradientFrame(m),
	}
}

func renderPane(m shellModel, spec chrome.PaneSpec) string {
	return chrome.RenderPane(spec, paneLook(m))
}
