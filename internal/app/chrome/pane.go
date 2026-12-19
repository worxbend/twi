package chrome

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

// PaneKind names a framed surface so its title glyph has one owner.
type PaneKind int

const (
	PaneChat PaneKind = iota
	PaneChannels
	PaneActivity
	PaneStreamInfo
	PaneMarkers
	PaneThemes
	PaneEmotes
	PaneCategory
	PaneInspect
	PanePalette
)

// paneIconGlyphs is each pane's title glyph: one cell wide, from the
// Geometric Shapes, Arrows and Mathematical Operators blocks, none of which
// a terminal draws as a two-cell emoji, so a frame never shifts.
var paneIconGlyphs = map[PaneKind]string{
	PaneChat:       "▤",
	PaneChannels:   "≡",
	PaneActivity:   "↯",
	PaneStreamInfo: "◎",
	PaneMarkers:    "◇",
	PaneThemes:     "◐",
	PaneEmotes:     "◡",
	PaneCategory:   "▦",
	PaneInspect:    "⊙",
	PanePalette:    "▸",
}

// PaneIcon returns the title glyph for kind.
func PaneIcon(kind PaneKind) string {
	return paneIconGlyphs[kind]
}

// PaneSpec describes a framed pane's title, body, dimensions, and focus state.
type PaneSpec struct {
	Icon          string
	Title         string
	Content       string
	Width         int
	ContentHeight int
	Padding       int
	Accent        string
	Focused       bool
}

// PaneLook holds the theme and shared-clock animation inputs for RenderPane.
type PaneLook struct {
	Palette       theme.Palette
	Border        string
	Canvas        string
	FocusRail     []string
	FocusPhase    int
	GradientFrame int
}

// PaneBodyStyle holds the exact visual parameters for a framed pane body.
type PaneBodyStyle struct {
	Width, ContentHeight, Padding int
	FG, Surface, CanvasBG         string
	RailColor, FrameColor         string
}

// RenderPane builds an exact-size panel with a rounded frame whose title
// occupies the top border row. This preserves layout capacity while giving
// every pane a surface fill, icon-bearing title, quiet frame, and
// independently colored left rail.
func RenderPane(spec PaneSpec, look PaneLook) string {
	if spec.Width <= 0 || spec.ContentHeight < 0 {
		return ""
	}
	if spec.Accent == "" {
		spec.Accent = look.Palette.Accent
	}
	if spec.Padding < 0 {
		spec.Padding = 0
	}

	railColor := spec.Accent
	if spec.Focused {
		if strings.EqualFold(spec.Accent, look.Palette.Accent) && look.FocusPhase >= 0 && look.FocusPhase < len(look.FocusRail) && look.FocusRail[look.FocusPhase] != "" {
			railColor = look.FocusRail[look.FocusPhase]
		} else if colors := theme.SeamlessGradient(spec.Accent, PaneGradientEnd(look.Palette, spec.Accent), max(len(look.FocusRail), 1)); len(colors) > 0 {
			railColor = colors[max(look.FocusPhase, 0)%len(colors)]
		}
	}
	// The left rail always carries the pane's own identity color, focused or
	// not, so panes stay recognizable at a glance. The rest of the frame only
	// picks that color up while focused - a fully lit outline is what actually
	// answers "where does my next keystroke go", since a shimmering rail alone
	// is easy to miss against a same-colored static rail on every other pane.
	frameColor := look.Border
	if spec.Focused {
		frameColor = railColor
	}
	title := PaneTitleLine(PaneTitle{
		Icon: spec.Icon, Title: spec.Title, Width: spec.Width,
		Rail: railColor, Frame: frameColor, Canvas: look.Canvas,
		Accent: spec.Accent, Focused: spec.Focused,
		Gradient: Gradient{
			Start: spec.Accent, End: PaneGradientEnd(look.Palette, spec.Accent),
			Background: look.Canvas, Phase: look.GradientFrame, Bold: true,
		},
	})
	return title + "\n" + RenderPaneBody(spec.Content, PaneBodyStyleFor(spec, look, railColor, frameColor))
}

// PaneBodyStyleFor builds the PaneBodyStyle for spec under look.
func PaneBodyStyleFor(spec PaneSpec, look PaneLook, railColor, frameColor string) PaneBodyStyle {
	return PaneBodyStyle{
		Width: spec.Width, ContentHeight: spec.ContentHeight, Padding: spec.Padding,
		FG: look.Palette.Foreground, Surface: look.Palette.Surface, CanvasBG: look.Canvas,
		RailColor: railColor, FrameColor: frameColor,
	}
}

// RenderPaneBody draws a framed pane body using a pre-sized fast path when the
// content already matches ContentHeight and inner content width, falling back
// to Lip Gloss otherwise.
func RenderPaneBody(content string, s PaneBodyStyle) string {
	if body, ok := RenderPaneBodyFast(content, s); ok {
		return body
	}
	return RenderPaneBodyLipgloss(content, s)
}

// RenderPaneBodyLipgloss is the reference Lip Gloss body renderer. Content
// is clipped to the body first, so it never grows past s.Width cells or
// ContentHeight rows.
func RenderPaneBodyLipgloss(content string, s PaneBodyStyle) string {
	content = widget.ClipBlock(content, s.Width-2-2*s.Padding, s.ContentHeight)
	return lipgloss.NewStyle().
		Width(s.Width).Height(s.ContentHeight+1).
		Foreground(lipgloss.Color(s.FG)).Background(lipgloss.Color(s.Surface)).
		BorderStyle(lipgloss.RoundedBorder()).
		BorderTop(false).BorderRight(true).BorderBottom(true).BorderLeft(true).
		BorderForeground(lipgloss.Color(s.FrameColor), lipgloss.Color(s.FrameColor), lipgloss.Color(s.FrameColor), lipgloss.Color(s.RailColor)).
		BorderBackground(lipgloss.Color(s.CanvasBG)).
		Padding(0, s.Padding).Render(content)
}

// RenderPaneBodyFast builds the pane body in one pre-grown Builder when every
// line is empty or matches the exact inner content width, and the line count
// matches. A negative padding or a frame with no inner width falls back.
func RenderPaneBodyFast(content string, s PaneBodyStyle) (string, bool) {
	innerWidth := s.Width - 2
	contentWidth := innerWidth - 2*s.Padding
	if s.Padding < 0 || innerWidth <= 0 || s.ContentHeight <= 0 || contentWidth <= 0 || strings.ContainsAny(content, "\r\t") {
		return "", false
	}
	sentinel := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FG)).Background(lipgloss.Color(s.Surface)).Render("\x00")
	before, after, ok := strings.Cut(sentinel, "\x00")
	if !ok {
		return "", false
	}
	prefix, suffix := before, after
	count, blanks := 0, 0
	for line := range strings.SplitSeq(content, "\n") {
		count++
		if count > s.ContentHeight || (line != "" && ansi.StringWidth(line) != contentWidth) {
			return "", false
		}
		if line == "" {
			blanks++
		}
	}
	if count != s.ContentHeight {
		return "", false
	}
	// Lip Gloss fills a short line after its right padding, in the background
	// alone, so an empty line ends in one fill as wide as the content. The
	// fill is built once and shared by every empty line.
	blank := ""
	if blanks > 0 {
		blank = widget.BackgroundSpaces(contentWidth, s.Surface)
	}
	left := lipgloss.NewStyle().Foreground(lipgloss.Color(s.RailColor)).Background(lipgloss.Color(s.CanvasBG)).Render("│")
	right := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FrameColor)).Background(lipgloss.Color(s.CanvasBG)).Render("│")
	bottom := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FrameColor)).Background(lipgloss.Color(s.CanvasBG)).Render("╰" + strings.Repeat("─", innerWidth) + "╯")
	pad := widget.BackgroundSpaces(s.Padding, s.Surface)
	var b strings.Builder
	b.Grow(len(content) + s.ContentHeight*(len(left)+len(right)+len(pad)*2+len(prefix)+len(suffix)+1) + blanks*len(blank) + len(bottom))
	for line := range strings.SplitSeq(content, "\n") {
		b.WriteString(left)
		b.WriteString(pad)
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteString(suffix)
		b.WriteString(pad)
		if line == "" {
			b.WriteString(blank)
		}
		b.WriteString(right)
		b.WriteByte('\n')
	}
	b.WriteString(bottom)
	return b.String(), true
}

// PaneGradientEnd picks a contrasting palette stop for a focused pane's gradient.
func PaneGradientEnd(p theme.Palette, start string) string {
	for _, candidate := range [5]string{p.Success, p.Warning, p.Accent, p.Error, p.Foreground} {
		if candidate != "" && !strings.EqualFold(candidate, start) {
			return candidate
		}
	}
	return start
}

// GradientEndFor keeps decorative gradients visible when a colorful theme
// intentionally reuses Accent for Success. Monochrome palettes remain solid
// so their absence of hue is preserved rather than silently colorized.
func GradientEndFor(p theme.Palette) string {
	if !strings.EqualFold(p.Accent, p.Success) {
		return p.Success
	}
	if !strings.EqualFold(p.Accent, p.Foreground) {
		return p.Warning
	}
	return p.Success
}
