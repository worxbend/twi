package chrome

import (
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

// HelpRow is one row of the help bar: key hints from the left, and Badge,
// such as the chat source, as a pill flush right. BadgePriority ranks the
// badge among the hints as HelpEntry.Priority does; zero ranks it below
// every hint.
type HelpRow struct {
	Entries       []widget.HelpEntry
	Badge         string
	BadgePriority int
}

// RenderHelpBar draws rows, each exactly width cells on the surface: every
// hint a keycap and a quiet label, the badge a pill on the raised fill. A
// row too narrow for all of them leaves hints and the badge out whole,
// lowest priority first, so a hint is never cut.
func RenderHelpBar(rows []HelpRow, width int, tokens theme.Tokens) string {
	style := StripStyle{Background: tokens.Surface, Separator: tokens.Faint}
	lines := make([]string, len(rows))
	for index, row := range rows {
		lines[index] = RenderStrip(fitWhole(helpSegments(row, tokens), width), width, style)
	}
	return strings.Join(lines, "\n")
}

func helpSegments(row HelpRow, tokens theme.Tokens) []Segment {
	segments := make([]Segment, 0, len(row.Entries)+1)
	for _, entry := range row.Entries {
		runs := []widget.Run{widget.Keycap(entry.Keys, tokens), {Text: entry.Label, Foreground: tokens.HintText}}
		segments = append(segments, Segment{Runs: runs, Priority: entry.Priority, Pill: true})
	}
	if row.Badge != "" {
		pill := widget.Run{Text: " " + row.Badge + " ", Foreground: tokens.Text, Background: tokens.SurfaceHi}
		priority := row.BadgePriority
		if priority == 0 {
			priority = minPriority(row.Entries) - 1
		}
		segments = append(segments, Segment{Runs: []widget.Run{pill}, Priority: priority, Zone: ZoneRight, Pill: true})
	}
	return segments
}

// fitWhole keeps, in their order, the segments that fit a strip width cells
// wide, taking them highest priority first. Unlike FitStrip it never cuts
// one, and a segment too wide to fit gives way to narrower ones ranked
// below it.
func fitWhole(segments []Segment, width int) []Placed {
	order := make([]int, len(segments))
	for index := range order {
		order[index] = index
	}
	slices.SortStableFunc(order, func(a, b int) int { return segments[b].Priority - segments[a].Priority })
	keep := make([]bool, len(segments))
	for _, index := range order {
		keep[index] = true
		if stripWidth(placedOf(segments, keep)) > width {
			keep[index] = false
		}
	}
	return placedOf(segments, keep)
}

func placedOf(segments []Segment, keep []bool) []Placed {
	placed := make([]Placed, 0, len(segments))
	for index, segment := range segments {
		if keep[index] {
			placed = append(placed, Placed{Segment: segment, Cells: runsWidth(segment.Runs)})
		}
	}
	return placed
}

func minPriority(entries []widget.HelpEntry) int {
	lowest := 0
	for index, entry := range entries {
		if index == 0 || entry.Priority < lowest {
			lowest = entry.Priority
		}
	}
	return lowest
}
