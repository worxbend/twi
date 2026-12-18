package chrome

import (
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// TabBar is what the tab strip shows: the tab labels in shortcut order, the
// index of the active one, and the identity chip's display-safe parts, such
// as "@viewer" and "#alpha". Either part may be empty.
type TabBar struct {
	Labels  []string
	Active  int
	User    string
	Channel string
}

// TabPill is one drawn tab: its index into TabBar.Labels and the half-open
// cell span [Start, End) it covers.
type TabPill struct {
	Index, Start, End int
	compact           bool
}

// TabStrip is a TabBar fitted to a width: the pills drawn from the left edge
// and the identity chip drawn flush right. The renderer and the mouse hit
// test both read it, so a click lands on the pill that was drawn.
type TabStrip struct {
	Pills     []TabPill
	ChipStart int
	user      string
	channel   string
	width     int
}

// How much of the tab row and of the identity chip a candidate layout shows.
type tabMode int

const (
	tabsFull tabMode = iota
	tabsCompact
	tabsActive
)

type chipMode int

const (
	chipFull chipMode = iota
	chipChannel
	chipCut
	chipNone
)

// tabLayouts is the order a shrinking tab bar falls back through: labels
// collapse to numbers, the chip drops the user, then the inactive tabs
// go, the channel is cut, and last the chip goes.
var tabLayouts = []struct {
	tabs tabMode
	chip chipMode
}{
	{tabsFull, chipFull}, {tabsCompact, chipFull}, {tabsCompact, chipChannel},
	{tabsActive, chipChannel}, {tabsActive, chipCut}, {tabsActive, chipNone},
}

// chipPad is the blank cell inside each end of the identity chip, and
// minChipChannel the fewest cells a cut channel keeps, ellipsis included.
const (
	chipPad        = 1
	chipSeparator  = " · "
	minChipChannel = 3
)

// LayoutTabBar fits bar into width cells: the first layout of tabLayouts
// that fits. A strip too narrow for even the active tab draws no pill.
func LayoutTabBar(bar TabBar, width int) TabStrip {
	for _, candidate := range tabLayouts {
		tabsWidth := tabRowWidth(bar, candidate.tabs)
		if tabsWidth > width {
			continue
		}
		user, channel, ok := chipParts(bar, candidate.chip, width-tabsWidth-1-2*chipPad)
		if !ok {
			continue
		}
		strip := TabStrip{Pills: tabPills(bar, candidate.tabs), user: user, channel: channel, width: width}
		strip.ChipStart = width - strip.chipWidth()
		return strip
	}
	return TabStrip{width: max(width, 0), ChipStart: max(width, 0)}
}

// TabAt is the index of the tab drawn at cell x, if any.
func (s TabStrip) TabAt(x int) (int, bool) {
	for _, pill := range s.Pills {
		if x >= pill.Start && x < pill.End {
			return pill.Index, true
		}
	}
	return 0, false
}

func (s TabStrip) chipWidth() int {
	text := s.chipText()
	if text == "" {
		return 0
	}
	return termtext.Width(text) + 2*chipPad
}

func (s TabStrip) chipText() string {
	if s.user == "" || s.channel == "" {
		return s.user + s.channel
	}
	return s.user + chipSeparator + s.channel
}

// chipParts is the chip a layout shows in room cells of text, or false when
// that chip does not fit. A strip without identity fits every layout with
// no chip at all, so it never drops tabs for one.
func chipParts(bar TabBar, mode chipMode, room int) (user, channel string, ok bool) {
	if bar.User == "" && bar.Channel == "" {
		return "", "", mode == chipFull || mode == chipNone
	}
	switch mode {
	case chipFull:
		user, channel = bar.User, bar.Channel
	case chipChannel:
		channel = bar.Channel
	case chipCut:
		if room < minChipChannel || bar.Channel == "" {
			return "", "", false
		}
		return "", widget.Cut(bar.Channel, room), true
	default:
		return "", "", true
	}
	if user == "" && channel == "" {
		return "", "", false
	}
	text := TabStrip{user: user, channel: channel}.chipText()
	return user, channel, termtext.Width(text) <= room
}

func tabPillText(bar TabBar, index int, compact bool) string {
	if compact {
		return " " + strconv.Itoa(index+1) + " "
	}
	return " " + strconv.Itoa(index+1) + " " + bar.Labels[index] + " "
}

// tabPillWidth is termtext.Width(tabPillText(bar, index, compact)) without
// building the text.
func tabPillWidth(bar TabBar, index int, compact bool) int {
	width := len(strconv.Itoa(index+1)) + 2
	if !compact {
		width += termtext.Width(bar.Labels[index]) + 1
	}
	return width
}

func tabRowWidth(bar TabBar, mode tabMode) int {
	if mode == tabsActive {
		if bar.Active < 0 || bar.Active >= len(bar.Labels) {
			return 0
		}
		return tabPillWidth(bar, bar.Active, true)
	}
	width := max(len(bar.Labels)-1, 0)
	for index := range bar.Labels {
		width += tabPillWidth(bar, index, mode == tabsCompact)
	}
	return width
}

// tabPills lays the pills of mode out from cell 0, one cell apart.
func tabPills(bar TabBar, mode tabMode) []TabPill {
	if mode == tabsActive {
		if bar.Active < 0 || bar.Active >= len(bar.Labels) {
			return nil
		}
		return []TabPill{{Index: bar.Active, End: tabPillWidth(bar, bar.Active, true), compact: true}}
	}
	pills := make([]TabPill, 0, len(bar.Labels))
	cursor := 0
	for index := range bar.Labels {
		end := cursor + tabPillWidth(bar, index, mode == tabsCompact)
		pills = append(pills, TabPill{Index: index, Start: cursor, End: end, compact: mode == tabsCompact})
		cursor = end + 1
	}
	return pills
}

// RenderTabBar draws strip on the track token: the active pill solid accent
// and bold, the others on the surface in quiet text, and the identity chip
// on the right. activeFG is the active pill's text, readable on Accent.
func RenderTabBar(bar TabBar, strip TabStrip, tokens theme.Tokens, activeFG string) string {
	if strip.width <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(strip.width + 64*(len(strip.Pills)+3))
	cursor := 0
	for _, pill := range strip.Pills {
		b.WriteString(widget.BackgroundSpaces(pill.Start-cursor, tokens.Track))
		text := tabPillText(bar, pill.Index, pill.compact)
		if pill.Index == bar.Active {
			b.WriteString(widget.StyledText(text, activeFG, tokens.Accent, true))
		} else {
			b.WriteString(widget.StyledText(text, tokens.HintText, tokens.Surface, false))
		}
		cursor = pill.End
	}
	b.WriteString(widget.BackgroundSpaces(strip.ChipStart-cursor, tokens.Track))
	if strip.chipWidth() > 0 {
		b.WriteString(widget.BackgroundSpaces(chipPad, tokens.Surface))
		if strip.user != "" {
			b.WriteString(widget.StyledText(strip.user, tokens.HintText, tokens.Surface, false))
			if strip.channel != "" {
				b.WriteString(widget.StyledText(chipSeparator, tokens.Faint, tokens.Surface, false))
			}
		}
		b.WriteString(widget.StyledText(strip.channel, tokens.Text, tokens.Surface, true))
		b.WriteString(widget.BackgroundSpaces(chipPad, tokens.Surface))
	}
	return b.String()
}
