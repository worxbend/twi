package widget

// components.go is twi's reusable design-system kit: the small, exact-width
// renderers every surface is built from. They exist so a tab pill, a status
// chip, a picker selection row, and a splash meter all make the same visual
// decisions in one place -- semantic tokens instead of raw palette fields,
// every cell carrying an explicit background (an inner ANSI reset must never
// expose the terminal's default background mid-line), and grapheme-safe width
// math throughout.
//
// Everything here is a pure function of its arguments plus the model's theme
// and frame clock, so the existing deterministic screenshot and polish tests
// keep working unchanged.

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// Run is one styled piece of a rendered line. An empty background means
// "inherit the line's background", which RenderRuns substitutes in. An empty
// foreground stays unstyled, as a blank theme color does everywhere else.
type Run struct {
	Text       string
	Foreground string
	Background string
	Bold       bool
	Italic     bool
}

// StyledText draws text in one foreground on an explicit background, the
// single-style counterpart to RenderRuns for callers that do their own width
// math. An empty or unparsable color is left unset, as lipgloss leaves it.
//
// A single line is wrapped in its SGR codes directly, byte for byte what
// lipgloss.Style.Render writes for it: Render runs its whole block layout
// (wrapping, padding, borders, margins) even for one span, and that was a
// quarter of a busy frame's CPU. Text with a newline, carriage return or
// tab still goes through lipgloss, which splits lines and expands tabs.
func StyledText(text, foreground, background string, bold bool) string {
	if strings.ContainsAny(text, "\n\r\t") {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color(foreground)).
			Background(lipgloss.Color(background)).
			Bold(bold).
			Render(text)
	}
	var attrs [3]string
	style := ansi.Style(attrs[:0])
	if bold {
		style = style.Bold()
	}
	if color := lipgloss.Color(foreground); color != (lipgloss.NoColor{}) {
		style = style.ForegroundColor(color)
	}
	if color := lipgloss.Color(background); color != (lipgloss.NoColor{}) {
		style = style.BackgroundColor(color)
	}
	return style.Styled(text)
}

// BackgroundSpaces paints count blank cells in background; zero or a
// negative count draws nothing.
func BackgroundSpaces(count int, background string) string {
	if count <= 0 {
		return ""
	}
	return StyledText(strings.Repeat(" ", count), "", background, false)
}

// RenderRuns draws runs left to right on background, padded or truncated to
// exactly width cells. Every cell leaves with an explicit background: the
// panes embed these lines inside an outer lipgloss style, and the first inner
// ANSI reset would otherwise drop everything after it to the terminal's
// default background.
func RenderRuns(width int, background string, runs ...Run) string {
	line, used := RenderRunsUnpadded(width, background, runs...)
	return line + BackgroundSpaces(width-used, background)
}

// RenderRunsUnpadded is RenderRuns without the trailing padding: the runs
// truncated to at most width cells, and the cells they occupy. Callers that
// lay out their own padding, like the composer, start from it.
func RenderRunsUnpadded(width int, background string, runs ...Run) (line string, used int) {
	if width <= 0 {
		return "", 0
	}
	var builder strings.Builder
	builder.Grow(width + len(runs)*styledRunBytes)
	for _, piece := range runs {
		if used >= width {
			break
		}
		if piece.Text == "" {
			continue
		}
		text, cells := termtext.TakeWithWidth(piece.Text, width-used)
		if text == "" {
			break
		}
		bg := piece.Background
		if bg == "" {
			bg = background
		}
		builder.WriteString(lipgloss.NewStyle().
			Foreground(lipgloss.Color(piece.Foreground)).
			Background(lipgloss.Color(bg)).
			Bold(piece.Bold).
			Italic(piece.Italic).
			Render(text))
		used += cells
	}
	return builder.String(), used
}

// styledRunBytes is about what one styled run adds around its text: a 24-bit
// foreground and background, attributes, and the reset. It sizes a line's
// Builder once instead of letting it grow run by run.
const styledRunBytes = 48

// Ellipsis ends a label that had to be shortened. It is one cell.
const Ellipsis = "…"

// Cut shortens s to at most cells, ending a cut with Ellipsis, so a label is
// either whole or visibly shortened. Spaces and "·" separators left before
// the ellipsis are trimmed: "Channels · 3" cut is "Channels…".
func Cut(s string, cells int) string {
	if cells <= 0 {
		return ""
	}
	if termtext.Width(s) <= cells {
		return s
	}
	return strings.TrimRight(termtext.Take(s, cells-1), " ·") + Ellipsis
}

// Count is n followed by the noun in its singular or plural form: "1
// command", "27 commands".
func Count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// Keycap draws one key the way every hint surface does (the help bar, the
// composer's reply and mention chips): " keys " on the raised fill in bold
// accent text, the keyboard's counterpart of a button.
func Keycap(keys string, tokens theme.Tokens) Run {
	return Run{Text: " " + keys + " ", Foreground: tokens.AccentText, Background: tokens.SurfaceHi, Bold: true}
}

// PickerSelectedPrefix is the plain-text marker every searchable overlay
// draws in front of its highlighted row.
const PickerSelectedPrefix = "> "
