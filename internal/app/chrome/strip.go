package chrome

import (
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
)

// Zone is the side of a strip a segment sits on.
type Zone int

const (
	// ZoneLeft segments start one cell in from the left edge.
	ZoneLeft Zone = iota
	// ZoneRight segments end one cell short of the right edge.
	ZoneRight
)

// Strip geometry: a blank cell at each end, at least zoneGap blank cells
// between the zones, and " · " between two text segments of one zone (one
// space beside a pill, whose own background already sets it apart).
const (
	stripPad        = 1
	zoneGap         = 2
	textSeparator   = " · "
	pillSeparator   = " "
	elasticMinCells = 12
	// minCutCells is the narrowest cut of the last segment left: one cell
	// of text and the ellipsis.
	minCutCells = 2
)

// Segment is one unit of a chrome strip. A strip that runs out of room
// drops its lowest-Priority segments whole (the later one first on a tie),
// cutting an Elastic one with Ellipsis before dropping it, so a segment is
// always whole, visibly cut, or absent.
type Segment struct {
	Runs     []widget.Run
	Priority int
	Zone     Zone
	// Pill segments carry their own background and padding.
	Pill bool
	// Elastic segments are free text, such as notices, that reads fine cut
	// down to elasticMinCells.
	Elastic bool
}

// Text is the segment's whole text.
func (s Segment) Text() string {
	return runsText(s.Runs)
}

// Placed is a segment a strip shows, Cells wide. Cells is below the
// segment's width when the strip had to cut it.
type Placed struct {
	Segment
	Cells int
}

// Drawn is the text the strip draws for p: the whole text, or a cut ending
// in Ellipsis (padded to Cells when a wide cluster did not fit).
func (p Placed) Drawn() string {
	return runsText(p.runs())
}

func (p Placed) runs() []widget.Run {
	return cutRuns(p.Runs, p.Cells, p.Pill)
}

// FitStrip keeps the segments a strip width cells wide can show, in their
// order. Left-zone segments must come before right-zone ones. Segments go
// lowest priority first until the rest fit, so the kept set only shrinks as
// the strip narrows and never trades an important segment for a small one.
func FitStrip(segments []Segment, width int) []Placed {
	placed := make([]Placed, 0, len(segments))
	for _, segment := range segments {
		if cells := runsWidth(segment.Runs); cells > 0 {
			placed = append(placed, Placed{Segment: segment, Cells: cells})
		}
	}
	for len(placed) > 0 {
		over := stripWidth(placed) - width
		if over <= 0 {
			break
		}
		victim := lowestPriority(placed)
		cells := placed[victim].Cells
		switch {
		case placed[victim].Elastic && cells-over >= min(elasticMinCells, cells):
			placed[victim].Cells = cells - over
		case len(placed) == 1 && cells-over >= minCutCells:
			placed[victim].Cells = cells - over
		default:
			placed = slices.Delete(placed, victim, victim+1)
		}
	}
	return placed
}

// StripStyle is a strip's background and separator colors.
type StripStyle struct {
	Background string
	Separator  string
}

// RenderStrip draws placed exactly width cells wide: the left zone from one
// cell in, the right zone flush against the last cell, blank fill between.
func RenderStrip(placed []Placed, width int, style StripStyle) string {
	if width <= 0 {
		return ""
	}
	used := stripWidth(placed)
	if used > width {
		return widget.BackgroundSpaces(width, style.Background)
	}
	fill := width - used
	var b strings.Builder
	b.Grow(width + len(placed)*64)
	b.WriteString(widget.BackgroundSpaces(stripPad, style.Background))
	for index, p := range placed {
		switch {
		case index > 0 && placed[index-1].Zone == p.Zone:
			b.WriteString(separator(placed[index-1], p, style))
		case p.Zone == ZoneRight:
			if index > 0 {
				fill += zoneGap
			}
			b.WriteString(widget.BackgroundSpaces(fill, style.Background))
			fill = 0
		}
		for _, run := range p.runs() {
			b.WriteString(drawRun(run, style.Background))
		}
	}
	b.WriteString(widget.BackgroundSpaces(fill+stripPad, style.Background))
	return b.String()
}

func separator(left, right Placed, style StripStyle) string {
	if left.Pill || right.Pill {
		return widget.BackgroundSpaces(len(pillSeparator), style.Background)
	}
	return widget.StyledText(textSeparator, style.Separator, style.Background, false)
}

// drawRun styles one run, its background defaulting to the strip's.
func drawRun(run widget.Run, background string) string {
	if run.Background != "" {
		background = run.Background
	}
	if run.Italic {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color(run.Foreground)).
			Background(lipgloss.Color(background)).
			Bold(run.Bold).Italic(true).Render(run.Text)
	}
	return widget.StyledText(run.Text, run.Foreground, background, run.Bold)
}

// stripWidth is the cells placed needs: the end pads, every segment, the
// separators inside each zone, and the least gap between the zones.
func stripWidth(placed []Placed) int {
	total := 2 * stripPad
	left, right := false, false
	for index, p := range placed {
		total += p.Cells
		if index > 0 && placed[index-1].Zone == p.Zone {
			total += separatorWidth(placed[index-1], p)
		}
		left = left || p.Zone == ZoneLeft
		right = right || p.Zone == ZoneRight
	}
	if left && right {
		total += zoneGap
	}
	return total
}

func separatorWidth(left, right Placed) int {
	if left.Pill || right.Pill {
		return len(pillSeparator)
	}
	return termtext.Width(textSeparator)
}

// lowestPriority is the index of the segment to give up first: the lowest
// priority, and of equal ones the last.
func lowestPriority(placed []Placed) int {
	victim := 0
	for index, p := range placed {
		if p.Priority <= placed[victim].Priority {
			victim = index
		}
	}
	return victim
}

// cutRuns shortens runs to exactly cells with Ellipsis in the style of the
// last run kept. A pill keeps its closing pad after the ellipsis.
func cutRuns(runs []widget.Run, cells int, pill bool) []widget.Run {
	if cells >= runsWidth(runs) {
		return runs
	}
	room := cells - termtext.Width(widget.Ellipsis)
	tail := widget.Ellipsis
	if pill {
		room--
		tail += " "
	}
	out := make([]widget.Run, 0, len(runs)+1)
	last := runs[0]
	for _, run := range runs {
		if room <= 0 {
			break
		}
		text, used := termtext.TakeWithWidth(run.Text, room)
		if text == "" {
			break
		}
		last = run
		run.Text = text
		out = append(out, run)
		room -= used
		if text != last.Text {
			break
		}
	}
	if n := len(out); n > 0 {
		out[n-1].Text = strings.TrimRight(out[n-1].Text, " ")
	}
	last.Text = tail
	out = append(out, last)
	if gap := cells - runsWidth(out); gap > 0 {
		out[len(out)-1].Text += strings.Repeat(" ", gap)
	}
	return out
}

func runsWidth(runs []widget.Run) int {
	cells := 0
	for _, run := range runs {
		cells += termtext.Width(run.Text)
	}
	return cells
}

func runsText(runs []widget.Run) string {
	if len(runs) == 1 {
		return runs[0].Text
	}
	var b strings.Builder
	for _, run := range runs {
		b.WriteString(run.Text)
	}
	return b.String()
}
