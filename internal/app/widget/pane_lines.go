package widget

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// PaneBodyStyle holds the exact visual parameters for a framed pane body.
type PaneBodyStyle struct {
	Width, ContentHeight, Padding int
	FG, Surface, CanvasBG         string
	RailColor, FrameColor         string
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

// RenderPaneBodyLipgloss is the reference Lip Gloss body renderer.
func RenderPaneBodyLipgloss(content string, s PaneBodyStyle) string {
	return lipgloss.NewStyle().
		Width(s.Width).Height(s.ContentHeight+1).
		Foreground(lipgloss.Color(s.FG)).Background(lipgloss.Color(s.Surface)).
		BorderStyle(lipgloss.NormalBorder()).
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
		blank = BackgroundSpaces(contentWidth, s.Surface)
	}
	left := lipgloss.NewStyle().Foreground(lipgloss.Color(s.RailColor)).Background(lipgloss.Color(s.CanvasBG)).Render("│")
	right := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FrameColor)).Background(lipgloss.Color(s.CanvasBG)).Render("│")
	bottom := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FrameColor)).Background(lipgloss.Color(s.CanvasBG)).Render("└" + strings.Repeat("─", innerWidth) + "┘")
	pad := BackgroundSpaces(s.Padding, s.Surface)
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

// PadPaneLines fits lines to a pane exactly height rows tall and width cells
// wide, padding with blanks and truncating any overflow.
//
// Panes are drawn into a fixed rectangle, so a short list has to be filled out
// rather than left ragged -- otherwise whatever was on screen before shows
// through the gap.
func PadPaneLines(lines []string, width, height int) []string {
	if height <= 0 {
		return nil
	}
	out := make([]string, 0, height)
	for i := range height {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, termtext.Fit(line, width))
	}
	return out
}

// PadRows appends blank rows of width cells until lines holds height rows.
// Every added row shares one blank string. Lines already height rows or
// longer are returned unchanged.
func PadRows(lines []string, width, height int) []string {
	if len(lines) >= height {
		return lines
	}
	blank := termtext.Fit("", width)
	for len(lines) < height {
		lines = append(lines, blank)
	}
	return lines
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
