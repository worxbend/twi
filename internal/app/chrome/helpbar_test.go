package chrome

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// TestHelpBarDropsWholeEntriesAtEveryWidth sweeps the compact footer and an
// overlay's footer from 0 to 200 cells. Every line is exactly the width, a
// hint is drawn whole ("keys label") or not at all, nothing is cut with an
// ellipsis, and the badge never stays while a hint is left out.
func TestHelpBarDropsWholeEntriesAtEveryWidth(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	bars := map[string]HelpRow{
		"compact": {Entries: widget.CompactFooter, Badge: "mock source: no network"},
		"picker":  {Entries: widget.ContextHelpEntries(widget.KeyContextPicker)},
	}
	for name, row := range bars {
		for width := 0; width <= 200; width++ {
			line := RenderHelpBar([]HelpRow{row}, width, tokens)
			if got := ansi.StringWidth(line); got != width {
				t.Fatalf("%s width %d drew %d cells", name, width, got)
			}
			plain := ansi.Strip(line)
			if strings.Contains(plain, widget.Ellipsis) {
				t.Fatalf("%s width %d cut a hint: %q", name, width, plain)
			}
			shown := 0
			for _, entry := range row.Entries {
				hint := " " + entry.Keys + " " + entry.Label
				if strings.Contains(plain, hint) {
					shown++
				} else if strings.Contains(plain, " "+entry.Label) && strings.Contains(plain, " "+entry.Keys+" ") {
					t.Fatalf("%s width %d split hint %q: %q", name, width, hint, plain)
				}
			}
			if strings.Contains(plain, row.Badge) && row.Badge != "" && shown < len(row.Entries) {
				t.Fatalf("%s width %d kept the badge over a hint: %q", name, width, plain)
			}
			if top := helpEntryWidth(row.Entries[0]) + 2*stripPad; width >= top && shown == 0 {
				t.Fatalf("%s width %d shows no hint though %d cells fit one: %q", name, width, top, plain)
			}
		}
	}
}

// TestHelpBarKeepsTheHighestPriorityHints checks the order hints go in: at
// the width of the four top hints only those four remain, in footer order.
func TestHelpBarKeepsTheHighestPriorityHints(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	keep := map[string]bool{"?": true, "q": true, "ctrl+p": true, "i/o": true}
	width := 2*stripPad + len(keep) - 1
	var want []string
	for _, entry := range widget.CompactFooter {
		if keep[entry.Keys] {
			width += helpEntryWidth(entry)
			want = append(want, " "+entry.Keys+" "+entry.Label)
		}
	}
	got := ansi.Strip(RenderHelpBar([]HelpRow{{Entries: widget.CompactFooter, Badge: "live IRC"}}, width, tokens))
	if trimmed := strings.TrimSpace(got); trimmed != strings.TrimSpace(strings.Join(want, " ")) {
		t.Fatalf("help bar at %d cells = %q, want %q", width, got, strings.Join(want, " "))
	}
}

func helpEntryWidth(entry widget.HelpEntry) int {
	return termtext.Width(" "+entry.Keys+" ") + termtext.Width(entry.Label)
}
