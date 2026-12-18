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

// keycap styles one keyboard hint the way help and footer surfaces draw it:
// raised fill, accent text, bold -- the keyboard-equivalent of a button.
func keycap(label string, tokens theme.Tokens) Run {
	return Run{
		Text:       label,
		Foreground: tokens.Accent,
		Background: tokens.SurfaceHi,
		Bold:       true,
	}
}

// SeparatorRun is the faint vertical divider between segments on chrome
// strips. It takes the exact text the line already carries (" | ") so the
// plain-text run a hit-test or assertion measures never changes.
func SeparatorRun(text string, tokens theme.Tokens) Run {
	return Run{Text: text, Foreground: tokens.Faint}
}

// StyleLineSpans re-styles an already-assembled plain line by cell spans
// without changing its text: each span colors [start, end) of the line's
// cells, everything outside the spans gets base. Chrome whose plain text is
// mirrored by mouse hit-testing (the tab bar) styles this way so the drawn
// run and the measured run cannot drift apart.
func StyleLineSpans(line string, width int, base Run, spans ...LineSpan) string {
	if width <= 0 {
		return ""
	}
	plain := termtext.Fit(line, width)
	// Resolve each cluster's piece by display cell and emit maximal
	// same-style byte slices directly from plain: ANSI must never land inside
	// a label, because rendering tests (and terminal search) match substrings
	// like "*1:Chat" on the styled line.
	var builder strings.Builder
	builder.Grow(len(plain) + 64)
	var current Run
	hasChunk := false
	chunkStart, bytePos, cell := 0, 0, 0
	flush := func(end int) {
		if !hasChunk || end <= chunkStart {
			return
		}
		builder.WriteString(lipgloss.NewStyle().
			Foreground(lipgloss.Color(current.Foreground)).
			Background(lipgloss.Color(current.Background)).
			Bold(current.Bold).
			Italic(current.Italic).
			Render(plain[chunkStart:end]))
	}
	for cluster, clusterWidth := range termtext.Clusters(plain) {
		piece := spanPieceAt(cell, base, spans)
		if !hasChunk {
			current, chunkStart, hasChunk = piece, bytePos, true
		} else if piece != current {
			flush(bytePos)
			current, chunkStart = piece, bytePos
		}
		bytePos += len(cluster)
		cell += clusterWidth
	}
	flush(bytePos)
	return builder.String()
}

func spanPieceAt(cell int, base Run, spans []LineSpan) Run {
	for _, span := range spans {
		if cell >= span.Start && cell < span.End {
			return span.Piece
		}
	}
	return base
}

// LineSpan colors the half-open cell range [Start, End) of a line with Piece.
type LineSpan struct {
	Start, End int
	Piece      Run
}

// PickerSelectedPrefix is the plain-text marker every searchable overlay
// draws in front of its highlighted row.
const PickerSelectedPrefix = "> "

// StylePickerLines styles the plain rows every searchable overlay builds
// (command palette, emote/channel/category pickers): the header row raised
// with an accent name, the highlighted row on the Selection token with an
// accent marker, the status and empty-list rows quiet. Text is never altered,
// only the spans it is drawn with.
func StylePickerLines(tokens theme.Tokens, rows FilterListRows, width int) []string {
	styled := make([]string, len(rows.Lines))
	for index, line := range rows.Lines {
		switch {
		case index == 0:
			styled[index] = RenderRuns(width, tokens.SurfaceHi, pickerHeaderRuns(line, tokens)...)
		case index == rows.SelectedRow:
			prefix, rest := "", line
			if after, marked := strings.CutPrefix(line, PickerSelectedPrefix); marked {
				prefix, rest = PickerSelectedPrefix, after
			}
			styled[index] = RenderRuns(width, tokens.Selection,
				Run{Text: prefix, Foreground: tokens.Accent, Background: tokens.Selection, Bold: true},
				Run{Text: rest, Foreground: tokens.SelectionText, Background: tokens.Selection, Bold: true},
			)
		case index == rows.StatusRow || index == rows.EmptyRow:
			styled[index] = RenderRuns(width, tokens.Surface, Run{Text: line, Foreground: tokens.Muted, Italic: true})
		default:
			styled[index] = RenderRuns(width, tokens.Surface, Run{Text: line, Foreground: tokens.Text})
		}
	}
	return styled
}

// pickerHeaderRuns styles an overlay's query row: the prompt name in bold
// accent, the typed query (everything from the first ": ") in primary text.
func pickerHeaderRuns(line string, tokens theme.Tokens) []Run {
	name, query, found := strings.Cut(line, ": ")
	runs := []Run{{Text: name, Foreground: tokens.Accent, Background: tokens.SurfaceHi, Bold: true}}
	if found {
		runs = append(runs, Run{Text: ": " + query, Foreground: tokens.Text, Background: tokens.SurfaceHi})
	}
	return runs
}

// FormLineKind says how StyleFormLines draws a form row. The code that
// builds a row sets it, so user text in a row (a stream title, a tag, a
// marker description) can never borrow a status colour.
type FormLineKind int

const (
	FormField    FormLineKind = iota // plain row; the zero value, so padding rows are plain
	FormHeader                       // pane title, with an optional " (hint)"
	FormSelected                     // the "> "-marked row
	FormError                        // every line of a failure message
	FormSuccess                      // a confirmation
	FormQuiet                        // in-progress or placeholder text
)

// FormLine is one row of a form-like tab screen and the kind it is drawn as.
type FormLine struct {
	Text string
	Kind FormLineKind
}

// FormLines gives each text, one row apiece, the same kind.
func FormLines(kind FormLineKind, texts ...string) []FormLine {
	lines := make([]FormLine, len(texts))
	for index, text := range texts {
		lines[index] = FormLine{Text: text, Kind: kind}
	}
	return lines
}

// PadFormLines fits each row to width and returns exactly height rows,
// filling the tail with blank field rows.
func PadFormLines(lines []FormLine, width, height int) []FormLine {
	if height <= 0 {
		return nil
	}
	padded := make([]FormLine, height)
	copy(padded, lines)
	for index := range padded {
		padded[index].Text = termtext.Fit(padded[index].Text, width)
	}
	return padded
}

// StyleFormLines styles the rows of the form-like tab screens (Stream Info,
// Stream Markers) by kind alone: the header gets an accent name with a muted
// hint, the selection is raised with an accent marker, failures use the
// error token, confirmations success, and in-progress or placeholder rows
// recede to mute. Each row is styled in as few chunks as possible so the
// strings tests match ("Title: Hello world", "Load failed: ...") stay
// contiguous.
func StyleFormLines(tokens theme.Tokens, lines []FormLine, width int) []string {
	styled := make([]string, len(lines))
	for index, line := range lines {
		styled[index] = styleFormLine(line, width, tokens)
	}
	return styled
}

func styleFormLine(line FormLine, width int, tokens theme.Tokens) string {
	switch line.Kind {
	case FormHeader:
		name, hint, found := strings.Cut(line.Text, " (")
		runs := []Run{{Text: name, Foreground: tokens.Accent, Background: tokens.SurfaceHi, Bold: true}}
		if found {
			runs = append(runs, Run{Text: " (" + hint, Foreground: tokens.Muted, Background: tokens.SurfaceHi})
		}
		return RenderRuns(width, tokens.SurfaceHi, runs...)
	case FormSelected:
		return RenderRuns(width, tokens.Selection,
			Run{Text: PickerSelectedPrefix, Foreground: tokens.Accent, Background: tokens.Selection, Bold: true},
			Run{Text: strings.TrimPrefix(line.Text, PickerSelectedPrefix), Foreground: tokens.SelectionText, Background: tokens.Selection, Bold: true},
		)
	case FormError:
		return RenderRuns(width, tokens.Surface, Run{Text: line.Text, Foreground: tokens.ErrorText})
	case FormSuccess:
		return RenderRuns(width, tokens.Surface, Run{Text: line.Text, Foreground: tokens.SuccessText, Bold: true})
	case FormQuiet:
		return RenderRuns(width, tokens.Surface, Run{Text: line.Text, Foreground: tokens.Muted})
	default:
		return RenderRuns(width, tokens.Surface, Run{Text: line.Text, Foreground: tokens.Text})
	}
}
