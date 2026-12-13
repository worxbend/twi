package app

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/termtext"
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

type paneGlyphs struct {
	emoji  string
	narrow string
}

// paneIconGlyphs is the emoji title used today and the one-cell fallback.
// The fallback is ASCII so its width does not depend on the terminal.
var paneIconGlyphs = map[paneKind]paneGlyphs{
	paneChat:       {emoji: "💬", narrow: "#"},
	paneChannels:   {emoji: "📡", narrow: "@"},
	paneActivity:   {emoji: "⚡", narrow: "!"},
	paneStreamInfo: {emoji: "📺", narrow: "i"},
	paneMarkers:    {emoji: "⏺", narrow: "o"},
	paneThemes:     {emoji: "🎨", narrow: "*"},
	paneEmotes:     {emoji: "😀", narrow: ":"},
	paneCategory:   {emoji: "🎮", narrow: "g"},
	paneInspect:    {emoji: "🔎", narrow: "?"},
	panePalette:    {emoji: "⌘", narrow: ">"},
}

// paneIcon returns the title glyph for kind. Emoji is the default; the narrow
// glyph is for terminals that cannot keep emoji on a two-cell width.
func (m shellModel) paneIcon(kind paneKind) string {
	glyphs, ok := paneIconGlyphs[kind]
	if !ok {
		return ""
	}
	if m.emojiIcons {
		return glyphs.emoji
	}
	return glyphs.narrow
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

// renderPane builds an exact-size panel whose title occupies the existing top
// border row. This preserves layout capacity while giving every pane a surface
// fill, icon-bearing title, quiet frame, and independently colored left rail.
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
		} else if colors := theme.SeamlessGradient(spec.accent, paneGradientEnd(m.theme.Palette, spec.accent), focusGradientSteps); len(colors) > 0 {
			railColor = colors[phase%len(colors)]
		}
	}
	// The left rail always carries the pane's own identity color, focused or
	// not, so panes stay recognizable at a glance. The rest of the frame only
	// picks that color up while focused - a fully lit outline is what actually
	// answers "where does my next keystroke go", since a shimmering rail alone
	// is easy to miss against a same-colored static rail on every other pane.
	frameColor := m.theme.Border
	if spec.focused {
		frameColor = railColor
	}
	title := m.paneTitleLine(spec, railColor, frameColor)
	body := lipgloss.NewStyle().
		Width(spec.width).Height(spec.contentHeight+1).
		Foreground(lipgloss.Color(m.theme.Foreground)).Background(lipgloss.Color(m.theme.Surface)).
		BorderStyle(lipgloss.NormalBorder()).
		BorderTop(false).BorderRight(true).BorderBottom(true).BorderLeft(true).
		BorderForeground(lipgloss.Color(frameColor), lipgloss.Color(frameColor), lipgloss.Color(frameColor), lipgloss.Color(railColor)).
		BorderBackground(lipgloss.Color(canvasBackground(m))).
		Padding(0, spec.padding).Render(spec.content)
	return title + "\n" + body
}

func (m shellModel) paneTitleLine(spec paneSpec, railColor, frameColor string) string {
	if spec.width <= 0 {
		return ""
	}
	if spec.width == 1 {
		return styledText("│", railColor, canvasBackground(m), true)
	}

	innerWidth := spec.width - 2
	label := strings.TrimSpace(strings.TrimSpace(spec.icon) + " " + strings.TrimSpace(spec.title))
	label = termtext.Take(label, clampMin(innerWidth-3, 0))
	prefix := "─ "
	if label == "" || innerWidth < 3 {
		prefix = ""
	}
	labelText := termtext.Take(prefix+label+" ", innerWidth)
	labelWidth := termtext.Width(labelText)
	remainder := strings.Repeat("─", clampMin(innerWidth-labelWidth, 0))

	left := styledText("┌", railColor, canvasBackground(m), true)
	var styledLabel string
	if spec.focused {
		styledLabel = gradientForegroundText(labelText, gradientStyle{
			start: spec.accent, end: paneGradientEnd(m.theme.Palette, spec.accent),
			background: canvasBackground(m), phase: gradientPhase(m, clampMin(labelWidth, 1)), bold: true,
		})
	} else {
		styledLabel = styledText(labelText, spec.accent, canvasBackground(m), true)
	}
	border := styledText(remainder+"┐", frameColor, canvasBackground(m), false)
	return left + styledLabel + border
}

func paneGradientEnd(p theme.Palette, start string) string {
	for _, candidate := range [5]string{p.Success, p.Warning, p.Accent, p.Error, p.Foreground} {
		if candidate != "" && !strings.EqualFold(candidate, start) {
			return candidate
		}
	}
	return start
}
