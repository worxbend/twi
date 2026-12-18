package widget

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// StylePickerLines styles the plain rows every searchable overlay builds
// (command palette, emote/channel/category pickers): the prompt row raised
// with an accent prompt and a quiet count, the highlighted row on the
// Selection token with an accent marker, the status and empty-list rows
// quiet, and each entry's tag and keycap flush right. A row's text may be a
// shorter frame of a typewriter reveal; it is drawn as far as it goes, and
// the asides and count are drawn whole from rows.
func StylePickerLines(tokens theme.Tokens, rows FilterListRows, width int) []string {
	styled := make([]string, len(rows.Lines))
	for index, line := range rows.Lines {
		switch {
		case index == 0:
			styled[index] = pickerPromptRow(line, rows, width, tokens)
		case index == rows.StatusRow || index == rows.EmptyRow:
			styled[index] = RenderRuns(width, tokens.Surface, Run{Text: line, Foreground: tokens.Muted, Italic: true})
		default:
			var aside FilterListAside
			if index < len(rows.Asides) {
				aside = rows.Asides[index]
			}
			styled[index] = pickerEntryRow(line, aside, index == rows.SelectedRow, width, tokens)
		}
	}
	return styled
}

// pickerPromptRow draws the prompt row on the raised fill: the prompt glyph
// in bold accent, the query in body text or the placeholder quiet, and the
// count flush right.
func pickerPromptRow(line string, rows FilterListRows, width int, tokens theme.Tokens) string {
	countCells := termtext.Width(rows.Count)
	text := termtext.Take(line, width-countCells)
	query := Run{Foreground: tokens.Text, Background: tokens.SurfaceHi}
	if rows.Placeholder {
		query.Foreground, query.Italic = tokens.MutedText, true
	}
	runs := []Run{{Text: text, Foreground: tokens.AccentText, Background: tokens.SurfaceHi, Bold: true}}
	if after, ok := strings.CutPrefix(text, FilterListPrompt); ok {
		runs[0].Text, query.Text = FilterListPrompt, after
		runs = append(runs, query)
	}
	line, used := RenderRunsUnpadded(width-countCells, tokens.SurfaceHi, runs...)
	line += BackgroundSpaces(width-countCells-used, tokens.SurfaceHi)
	if rows.Count == "" {
		return line
	}
	return line + StyledText(rows.Count, tokens.MutedText, tokens.SurfaceHi, false)
}

// pickerEntryRow draws one entry: the marker and label, on the Selection
// fill when selected, then its tag quiet and its keycap.
func pickerEntryRow(line string, aside FilterListAside, selected bool, width int, tokens theme.Tokens) string {
	background, foreground, tagColor := tokens.Surface, tokens.Text, tokens.MutedText
	text := termtext.Take(line, width-aside.Cells())
	runs := make([]Run, 0, 4)
	if selected {
		background, foreground, tagColor = tokens.Selection, tokens.SelectionText, tokens.SelectionText
		if after, marked := strings.CutPrefix(text, PickerSelectedPrefix); marked {
			runs = append(runs, Run{Text: PickerSelectedPrefix, Foreground: tokens.Accent, Background: background, Bold: true})
			text = after
		}
	}
	runs = append(runs, Run{Text: text, Foreground: foreground, Background: background, Bold: selected})
	line, used := RenderRunsUnpadded(width-aside.Cells(), background, runs...)
	line += BackgroundSpaces(width-aside.Cells()-used, background)
	if aside.Tag != "" {
		line += StyledText(aside.Tag, tagColor, background, false)
		if aside.Key != "" {
			line += BackgroundSpaces(1, background)
		}
	}
	if aside.Key != "" {
		key := Keycap(aside.Key, tokens)
		line += StyledText(key.Text, key.Foreground, key.Background, key.Bold)
	}
	return line
}
