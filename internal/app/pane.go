package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

// paneKind names a framed surface so its title glyph has one owner.
type paneKind int

const (
	paneChat paneKind = iota
	paneChannels
	paneActivity
	paneStreamInfo
	paneMarkers
	paneThemes
	paneEmotes
	paneCategory
	paneInspect
	panePalette
)

// paneIconGlyphs is each pane's title glyph: one cell wide, from the
// Geometric Shapes, Arrows and Mathematical Operators blocks, none of which
// a terminal draws as a two-cell emoji, so a frame never shifts.
var paneIconGlyphs = map[paneKind]string{
	paneChat:       "▤",
	paneChannels:   "≡",
	paneActivity:   "↯",
	paneStreamInfo: "◎",
	paneMarkers:    "◇",
	paneThemes:     "◐",
	paneEmotes:     "◡",
	paneCategory:   "▦",
	paneInspect:    "⊙",
	panePalette:    "▸",
}

// paneIcon returns the title glyph for kind.
func (m shellModel) paneIcon(kind paneKind) string {
	return paneIconGlyphs[kind]
}

// frameAccent is the colour of a pane frame. Status colours stay on state.
func (m shellModel) frameAccent() string { return m.theme.Accent }

type paneSpec struct {
	icon          string
	title         string
	content       string
	width         int
	contentHeight int
	padding       int
	accent        string
	focused       bool
}

func canvasBackground(m shellModel) string {
	return tokens(m).Canvas
}

// renderPane builds an exact-size panel with a rounded frame whose title
// occupies the top border row. This preserves layout capacity while giving
// every pane a surface fill, icon-bearing title, quiet frame, and
// independently colored left rail.
func renderPane(m shellModel, spec paneSpec) string {
	if spec.width <= 0 || spec.contentHeight < 0 {
		return ""
	}
	if spec.accent == "" {
		spec.accent = m.theme.Accent
	}
	if spec.padding < 0 {
		spec.padding = 0
	}

	railColor := spec.accent
	if spec.focused {
		phase := gradientPhase(m, focusGradientSteps)
		if strings.EqualFold(spec.accent, m.theme.Accent) && m.theme.focus.paneRail[phase] != "" {
			railColor = m.theme.focus.paneRail[phase]
		} else if colors := theme.SeamlessGradient(spec.accent, widget.PaneGradientEnd(m.theme.Palette, spec.accent), focusGradientSteps); len(colors) > 0 {
			railColor = colors[phase%len(colors)]
		}
	}
	// The left rail always carries the pane's own identity color, focused or
	// not, so panes stay recognizable at a glance. The rest of the frame only
	// picks that color up while focused - a fully lit outline is what actually
	// answers "where does my next keystroke go", since a shimmering rail alone
	// is easy to miss against a same-colored static rail on every other pane.
	frameColor := m.theme.tokens.Border
	if spec.focused {
		frameColor = railColor
	}
	title := m.paneTitleLine(spec, railColor, frameColor)
	return title + "\n" + widget.RenderPaneBody(spec.content, paneBodyStyle(m, spec, railColor, frameColor))
}

func paneBodyStyle(m shellModel, spec paneSpec, railColor, frameColor string) widget.PaneBodyStyle {
	return widget.PaneBodyStyle{
		Width: spec.width, ContentHeight: spec.contentHeight, Padding: spec.padding,
		FG: m.theme.Foreground, Surface: m.theme.Surface, CanvasBG: canvasBackground(m),
		RailColor: railColor, FrameColor: frameColor,
	}
}

func (m shellModel) paneTitleLine(spec paneSpec, railColor, frameColor string) string {
	canvas := canvasBackground(m)
	return chrome.PaneTitleLine(chrome.PaneTitle{
		Icon: spec.icon, Title: spec.title, Width: spec.width,
		Rail: railColor, Frame: frameColor, Canvas: canvas,
		Accent: spec.accent, Focused: spec.focused,
		Gradient: chrome.Gradient{
			Start: spec.accent, End: widget.PaneGradientEnd(m.theme.Palette, spec.accent),
			Background: canvas, Phase: gradientFrame(m), Bold: true,
		},
	})
}
