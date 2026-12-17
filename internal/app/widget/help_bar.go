package widget

import (
	"strings"

	"github.com/worxbend/twi/internal/theme"
)

// helpBarGlyph leads the first help row. It is dropped below
// helpBarGlyphMinWidth cells, where the keys need every column.
const (
	helpBarGlyph         = "⌨ "
	helpBarGlyphMinWidth = 6
)

// RenderHelpBar draws the help rows, each exactly width cells on the Surface
// token, joined by newlines. The first row leads with a keyboard glyph once
// the bar is wide enough to spare it.
func RenderHelpBar(lines []string, width int, tokens theme.Tokens) string {
	styled := make([]string, len(lines))
	for i, line := range lines {
		if i == 0 && width >= helpBarGlyphMinWidth {
			line = helpBarGlyph + strings.TrimLeft(line, " ")
		}
		styled[i] = RenderRuns(width, tokens.Surface, helpLineRuns(line, tokens)...)
	}
	return strings.Join(styled, "\n")
}

// helpLineRuns styles one help row without changing its text: the "keys"
// half of each "keys: description" part becomes a keycap (raised fill,
// accent, bold), descriptions stay muted, and the " | " group separators
// recede to faint. Parts with no ": " (the compact fallbacks) pass through
// quietly.
func helpLineRuns(line string, tokens theme.Tokens) []Run {
	var runs []Run
	parts := strings.Split(line, " | ")
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, SeparatorRun(" | ", tokens))
		}
		if keys, description, found := strings.Cut(part, ": "); found {
			runs = append(runs, keycap(keys, tokens))
			runs = append(runs, Run{Text: ": ", Foreground: tokens.Faint})
			runs = append(runs, Run{Text: description, Foreground: tokens.Muted})
		} else if rest, ok := strings.CutPrefix(part, helpBarGlyph); ok {
			runs = append(runs, Run{Text: helpBarGlyph, Foreground: tokens.Accent, Bold: true})
			runs = append(runs, Run{Text: rest, Foreground: tokens.Muted})
		} else {
			runs = append(runs, Run{Text: part, Foreground: tokens.Muted})
		}
	}
	return runs
}
