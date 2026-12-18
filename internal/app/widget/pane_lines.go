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

// RenderPaneBodyLipgloss is the reference Lip Gloss body renderer. Content
// is clipped to the body first, so it never grows past s.Width cells or
// ContentHeight rows.
func RenderPaneBodyLipgloss(content string, s PaneBodyStyle) string {
	content = ClipBlock(content, s.Width-2-2*s.Padding, s.ContentHeight)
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
		blank = BackgroundSpaces(contentWidth, s.Surface)
	}
	left := lipgloss.NewStyle().Foreground(lipgloss.Color(s.RailColor)).Background(lipgloss.Color(s.CanvasBG)).Render("│")
	right := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FrameColor)).Background(lipgloss.Color(s.CanvasBG)).Render("│")
	bottom := lipgloss.NewStyle().Foreground(lipgloss.Color(s.FrameColor)).Background(lipgloss.Color(s.CanvasBG)).Render("╰" + strings.Repeat("─", innerWidth) + "╯")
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

// JoinColumns sets right beside left, line by line, and returns what
// lipgloss.JoinHorizontal(lipgloss.Top, left, right) returns for blocks the
// layout has already sized: every line of a block exactly the block's width,
// with no tab or carriage return. Blocks of equal height are zipped without
// measuring a line; blocks of different heights go to
// lipgloss.JoinHorizontal, which pads the shorter one. A line of the wrong
// width is not padded here, so a caller that needs an exact frame checks
// every line afterwards, as the shell's canvas paint does.
func JoinColumns(left, right string) string {
	return JoinColumnsWith(left, "", right)
}

// JoinColumnsWith is JoinColumns with between, one styled line such as a
// blank gutter cell, drawn between left and right on every line.
func JoinColumnsWith(left, between, right string) string {
	lines, rightLines := strings.Count(left, "\n"), strings.Count(right, "\n")
	if lines != rightLines {
		if between == "" {
			return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
		}
		gutter := strings.Repeat(between+"\n", max(lines, rightLines)) + between
		return lipgloss.JoinHorizontal(lipgloss.Top, left, gutter, right)
	}
	var b strings.Builder
	b.Grow(len(left) + len(right) + (lines+1)*len(between))
	for {
		l, leftRest, more := strings.Cut(left, "\n")
		r, rightRest, _ := strings.Cut(right, "\n")
		b.WriteString(l)
		b.WriteString(between)
		b.WriteString(r)
		if !more {
			return b.String()
		}
		b.WriteByte('\n')
		left, right = leftRest, rightRest
	}
}

// ClipBlock cuts every line of content to at most width cells, never
// splitting an escape sequence, and drops the lines past height. Lip Gloss
// Width word-wraps an over-wide line and treats Height as a minimum, so a
// block that must keep an exact size is clipped before it is rendered: a
// width mistake then costs right-edge cells, never extra rows.
func ClipBlock(content string, width, height int) string {
	var b strings.Builder
	b.Grow(len(content))
	row := 0
	for line := range strings.SplitSeq(content, "\n") {
		if row >= height {
			break
		}
		if row > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(ansi.Truncate(line, max(width, 0), ""))
		row++
	}
	return b.String()
}

// FitStyledLines fits lines to exactly height rows of width cells, padding
// with blanks and truncating any overflow; a height of zero or less yields
// nil. Lines may be styled: each is cut with ansi.Truncate, which never
// splits an escape sequence and drops a wide cluster that would cross the
// edge, then padded with spaces to width. Rows past the end of lines share
// one blank string.
func FitStyledLines(lines []string, width, height int) []string {
	if height <= 0 {
		return nil
	}
	width = max(width, 0)
	blank := strings.Repeat(" ", width)
	out := make([]string, 0, height)
	for i := range height {
		if i >= len(lines) || width == 0 {
			out = append(out, blank)
			continue
		}
		row := ansi.Truncate(lines[i], width, "")
		if gap := width - ansi.StringWidth(row); gap > 0 {
			row += blank[:gap]
		}
		out = append(out, row)
	}
	return out
}

// PadPaneLines fits plain-text lines to a pane exactly height rows tall and
// width cells wide, padding with blanks and truncating any overflow. It
// measures with termtext, which counts the bytes of an escape sequence as
// text, so a styled line goes through FitStyledLines instead.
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
