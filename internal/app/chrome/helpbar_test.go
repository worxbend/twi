package chrome

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// TestHelpBarDropsWholeEntriesAtEveryWidth sweeps the compact footer, the
// expanded help's session row and an overlay's footer from 0 to 200 cells.
// Every line is exactly the width, a hint is drawn whole ("keys label") or
// not at all, nothing is cut with an ellipsis, and the badge never takes the
// place of a hint ranked above it: those hints are the ones the row shows
// without its badge.
func TestHelpBarDropsWholeEntriesAtEveryWidth(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	bars := map[string]HelpRow{
		"compact":  {Entries: widget.CompactFooter, Badge: "mock source: no network", BadgePriority: widget.SourceBadgePriority},
		"session":  {Entries: widget.HelpGroupEntries(widget.KeyGroupSession), Badge: "live IRC"},
		"picker":   {Entries: widget.ContextHelpEntries(widget.KeyContextPicker)},
		"inspect":  {Entries: widget.ContextHelpEntries(widget.KeyContextInspect)},
		"composer": {Entries: widget.ContextHelpEntries(widget.KeyContextComposer)},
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
			bare := ansi.Strip(RenderHelpBar([]HelpRow{{Entries: row.Entries}}, width, tokens))
			shown := 0
			for _, entry := range row.Entries {
				hint := " " + entry.Keys + " " + entry.Label
				if strings.Contains(plain, hint) {
					shown++
				} else if strings.Contains(plain, " "+entry.Label) && strings.Contains(plain, " "+entry.Keys+" ") {
					t.Fatalf("%s width %d split hint %q: %q", name, width, hint, plain)
				}
				if entry.Priority > row.BadgePriority && strings.Contains(bare, hint) != strings.Contains(plain, hint) {
					t.Fatalf("%s width %d: the badge moved hint %q\nwith    %q\nwithout %q", name, width, hint, plain, bare)
				}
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

// TestHelpBarSourceBadgeRank pins where the compact footer's source badge
// ranks: below the palette, compose, help and quit hints, so it never takes
// their place (TestHelpBarDropsWholeEntriesAtEveryWidth), and high enough to
// show from 100 columns even as "mock source: no network", beside them.
func TestHelpBarSourceBadgeRank(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	core := map[string]bool{"?": true, "q": true, "ctrl+p": true, "i/o": true}
	for _, entry := range widget.CompactFooter {
		if core[entry.Keys] && entry.Priority <= widget.SourceBadgePriority {
			t.Fatalf("core hint %q ranks %d, at or below the source badge's %d", entry.Keys, entry.Priority, widget.SourceBadgePriority)
		}
	}
	for _, badge := range []string{"mock source: no network", "live IRC", "local history", "Twitch eventsub"} {
		row := HelpRow{Entries: widget.CompactFooter, Badge: badge, BadgePriority: widget.SourceBadgePriority}
		for width := 100; width <= 200; width++ {
			if got := ansi.Strip(RenderHelpBar([]HelpRow{row}, width, tokens)); !strings.Contains(got, " "+badge+" ") {
				t.Fatalf("%q at %d cells left out the badge: %q", badge, width, got)
			}
		}
	}
	at100 := ansi.Strip(RenderHelpBar([]HelpRow{{Entries: widget.CompactFooter, Badge: "mock source: no network", BadgePriority: widget.SourceBadgePriority}}, 100, tokens))
	for _, entry := range widget.CompactFooter {
		if core[entry.Keys] && !strings.Contains(at100, " "+entry.Keys+" "+entry.Label) {
			t.Fatalf("help bar at 100 cells left out core hint %q: %q", entry.Keys, at100)
		}
	}
}
