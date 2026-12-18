package widget

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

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

// FormLine is one row of a form-like screen and the kind it is drawn as.
// A row of a key/value table (see FieldRows) carries its key column in
// Key, the marker and the padded field name, and the value in Text.
type FormLine struct {
	Text string
	Kind FormLineKind
	Key  string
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
// filling the tail with blank field rows. A key/value row fits its value
// into what the key column leaves.
func PadFormLines(lines []FormLine, width, height int) []FormLine {
	if height <= 0 {
		return nil
	}
	padded := make([]FormLine, height)
	copy(padded, lines)
	for index := range padded {
		keyCells := termtext.Width(padded[index].Key)
		padded[index].Key = Cut(padded[index].Key, width)
		padded[index].Text = termtext.Fit(padded[index].Text, width-keyCells)
	}
	return padded
}

// Field is one row of a key/value table: a name and its value.
type Field struct {
	Key, Value string
}

// fieldKeyGap is the blank cells between a table's key column and its
// values.
const fieldKeyGap = 2

// FieldRows lays fields out as a key/value table width cells wide: each key
// padded to the longest one, its value beside it, and a value too long for
// its column wrapped under a hanging indent, a word wider than the column
// broken across rows. selected marks one field with PickerSelectedPrefix
// and draws all its rows selected; a negative selected makes a read-only
// table with a one-cell margin instead of the marker column.
func FieldRows(fields []Field, selected, width int) []FormLine {
	lead, keyWidth := 1, 0
	if selected >= 0 {
		lead = termtext.Width(PickerSelectedPrefix)
	}
	for _, field := range fields {
		keyWidth = max(keyWidth, termtext.Width(field.Key))
	}
	indent := lead + keyWidth + fieldKeyGap
	lines := make([]FormLine, 0, len(fields))
	for index, field := range fields {
		marker, kind := strings.Repeat(" ", lead), FormField
		if index == selected {
			marker, kind = PickerSelectedPrefix, FormSelected
		}
		key := termtext.Fit(marker+field.Key, indent)
		for _, chunk := range wrapCells(field.Value, max(width-indent, 1)) {
			lines = append(lines, FormLine{Key: key, Text: chunk, Kind: kind})
			key = strings.Repeat(" ", indent)
		}
	}
	return lines
}

// wrapCells word-wraps text into rows at most cells wide, breaking a word
// that is wider than a row. Text that fits is one row, kept as typed.
func wrapCells(text string, cells int) []string {
	if termtext.Width(text) <= cells {
		return []string{text}
	}
	var rows []string
	for _, row := range termtext.WrapIndented(text, "", cells) {
		for termtext.Width(row) > cells {
			head := termtext.Take(row, cells)
			if head == "" {
				break
			}
			rows = append(rows, head)
			row = row[len(head):]
		}
		rows = append(rows, row)
	}
	return rows
}

// StyleFormLines styles the rows of the form-like screens (Stream Info,
// Stream Markers, Inspect) by kind alone: the header gets an accent name
// with a muted hint, the selection is raised with an accent marker,
// failures use the error token, confirmations success, and in-progress or
// placeholder rows recede to mute. A key/value row draws its key quiet and
// its value in body text. Each row is styled in as few chunks as possible
// so the strings tests match ("Load failed: ...") stay contiguous.
func StyleFormLines(tokens theme.Tokens, lines []FormLine, width int) []string {
	styled := make([]string, len(lines))
	for index, line := range lines {
		if line.Key != "" {
			styled[index] = styleFieldLine(line, width, tokens)
			continue
		}
		styled[index] = styleFormLine(line, width, tokens)
	}
	return styled
}

// styleFieldLine draws a key/value row: on the Selection fill with an
// accent marker and bold value when selected, else a quiet key and the
// value in body text.
func styleFieldLine(line FormLine, width int, tokens theme.Tokens) string {
	if line.Kind == FormSelected {
		marker, key := "", line.Key
		if after, ok := strings.CutPrefix(key, PickerSelectedPrefix); ok {
			marker, key = PickerSelectedPrefix, after
		}
		return RenderRuns(width, tokens.Selection,
			Run{Text: marker, Foreground: tokens.Accent, Bold: true},
			Run{Text: key, Foreground: tokens.SelectionText},
			Run{Text: line.Text, Foreground: tokens.SelectionText, Bold: true},
		)
	}
	return RenderRuns(width, tokens.Surface,
		Run{Text: line.Key, Foreground: tokens.MutedText},
		Run{Text: line.Text, Foreground: tokens.Text},
	)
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
