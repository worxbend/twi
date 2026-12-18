package chrome

import (
	"strconv"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// SidebarClose is the close affordance at the end of the highlighted row
// while the sidebar has focus: x closes that channel, and so does a click on
// these two cells.
const SidebarClose = " ✕"

// sidebarCloseCells is the width of SidebarClose.
var sidebarCloseCells = termtext.Width(SidebarClose)

const (
	// sidebarEdge marks the active channel's row at its left edge, so the
	// row reads as active without its accent fill.
	sidebarEdge = "▌"
	// sidebarFilterMark flags a channel with a local message filter on.
	sidebarFilterMark = " f"
	// sidebarNameMinCells is the least of "#channel" a row keeps, "…"
	// included, before it drops the unread pill.
	sidebarNameMinCells = 5
	// sidebarUnreadCap is the largest count the unread pill spells out.
	sidebarUnreadCap = 99
	// sidebarHintMinCells is the least of the footer hint's description
	// kept, "…" included; with less room the hint is dropped whole.
	sidebarHintMinCells = 5
	// sidebarPrefixCells is the edge and the connection mark: "▌ ● ".
	sidebarPrefixCells = 4
	// sidebarRowRuns is about how many styled runs a row draws, and
	// sidebarRunBytes what one adds around its text, to size a line once.
	sidebarRowRuns  = 7
	sidebarRunBytes = 48
)

// channelDot is a connection state's mark: the glyph between spaces, so a
// row writes it as one segment, and the kind that colors it.
type channelDot struct {
	glyph string
	kind  theme.Kind
}

// The connection marks a channel row can start with.
const (
	dotUnknown = iota
	dotConnected
	dotConnecting
	dotDown
	channelDotCount
)

var channelDots = [channelDotCount]channelDot{
	dotUnknown:    {" ◌ ", theme.KindNeutral},
	dotConnected:  {" ● ", theme.KindSuccess},
	dotConnecting: {" ◌ ", theme.KindWarning},
	dotDown:       {" ✕ ", theme.KindError},
}

// channelDotOf maps a channel's connection state onto its mark: ● once
// connected, ◌ while connecting or reconnecting, ✕ once disconnected, failed
// or closed, and a muted ◌ for a state the channel has not reported.
func channelDotOf(status livechat.ConnectionStatus) int {
	switch status {
	case livechat.ConnectionConnected:
		return dotConnected
	case livechat.ConnectionConnecting, livechat.ConnectionReconnecting:
		return dotConnecting
	case livechat.ConnectionDisconnected, livechat.ConnectionFailed, livechat.ConnectionClosed:
		return dotDown
	default:
		return dotUnknown
	}
}

// SidebarRow is one open channel as the sidebar lists it.
type SidebarRow struct {
	Name   string
	Status livechat.ConnectionStatus
	// Unread is the channel's unread count; the row shows a pill above 0.
	Unread int
	// Filtered marks a channel with a local message filter on.
	Filtered bool
	// Active is the channel chat shows: an accent edge, an accent-tinted
	// fill and a bold name.
	Active bool
	// Cursor is the highlighted row while the sidebar has focus: a raised
	// fill and SidebarClose at its end.
	Cursor bool
}

// sidebarRowInks is one row style: its fill and the inks drawn on it.
type sidebarRowInks struct {
	background        string
	edge, name, quiet widget.Ink
	dots              [channelDotCount]widget.Ink
}

// SidebarInks are the styles of the sidebar's rows and footer hint,
// formatted once per theme by NewSidebarInks.
type SidebarInks struct {
	plain, cursor, active sidebarRowInks
	pill, hintKeys, hint  widget.Ink
}

// NewSidebarInks formats the sidebar styles for tokens. Rows sit on Surface,
// the cursor row on SurfaceHi and the active row on Selection; the unread
// pill is pillFG on Accent, as the active tab pill is. Text clears 4.5:1 on
// its row; a mark whose color misses 3:1 there takes the row's text color,
// and its glyph alone tells the state.
func NewSidebarInks(tokens *theme.Tokens, pillFG string) SidebarInks {
	row := func(background, name, quiet string, bold bool) sidebarRowInks {
		inks := sidebarRowInks{
			background: background,
			edge:       widget.NewInk(readableMark(tokens.Accent, background, name), background, true),
			name:       widget.NewInk(name, background, bold),
			quiet:      widget.NewInk(quiet, background, false),
		}
		for index, dot := range channelDots {
			inks.dots[index] = widget.NewInk(readableMark(tokens.KindText(dot.kind), background, name), background, false)
		}
		return inks
	}
	cursorName := theme.ContrastCorrectedForeground(tokens.Text, tokens.SurfaceHi, tokens.SelectionText)
	cursorQuiet := theme.ContrastCorrectedForeground(tokens.MutedText, tokens.SurfaceHi, cursorName)
	return SidebarInks{
		plain:    row(tokens.Surface, tokens.Text, tokens.MutedText, false),
		cursor:   row(tokens.SurfaceHi, cursorName, cursorQuiet, false),
		active:   row(tokens.Selection, tokens.SelectionText, tokens.SelectionText, true),
		pill:     widget.NewInk(pillFG, tokens.Accent, true),
		hintKeys: widget.NewInk(tokens.MutedText, tokens.Surface, true),
		hint:     widget.NewInk(tokens.MutedText, tokens.Surface, false),
	}
}

// markContrast is the WCAG non-text floor a connection mark or the active
// edge keeps against its row.
const markContrast = 3.0

// readableMark is color when it clears markContrast on background, else
// fallback.
func readableMark(color, background, fallback string) string {
	if theme.Contrast(color, background) >= markContrast {
		return color
	}
	return fallback
}

func (inks *SidebarInks) rowInks(row SidebarRow) *sidebarRowInks {
	switch {
	case row.Active:
		return &inks.active
	case row.Cursor:
		return &inks.cursor
	default:
		return &inks.plain
	}
}

// Line paints row on exactly width cells: "▌ ● #channel   f  3  ✕". The
// close affordance, when drawn, takes the last two cells. A name that does
// not fit ends with "…"; the filter mark goes before the name is cut, and
// the unread pill before it is cut below sidebarNameMinCells.
func (inks *SidebarInks) Line(row SidebarRow, width int) string {
	if width <= 0 {
		return ""
	}
	look := inks.rowInks(row)
	closing := row.Cursor && width >= sidebarCloseCells
	end := width
	if closing {
		end -= sidebarCloseCells
	}
	extras := sidebarExtrasOf(row, end, closing)

	line := widget.StyledLine{Width: end, Background: look.background}
	line.Grow(width + len(row.Name) + sidebarRowRuns*sidebarRunBytes)
	if row.Active {
		line.WriteInk(sidebarEdge, look.edge)
	} else {
		line.WriteInk(" ", look.quiet)
	}
	dot := channelDotOf(row.Status)
	line.WriteInk(channelDots[dot].glyph, look.dots[dot])
	writeSidebarName(&line, row.Name, extras.nameRoom, look.name)
	line.WriteInk(widget.BlankCells(end-line.Used-extras.width), look.quiet)
	if extras.filter {
		line.WriteInk(sidebarFilterMark, look.quiet)
	}
	if extras.pill != "" {
		line.WriteInk(" ", look.quiet)
		line.WriteInk(extras.pill, inks.pill)
	}
	line.WriteInk(widget.BlankCells(extras.margin), look.quiet)
	line.Width = width
	if closing {
		line.WriteInk(SidebarClose, look.quiet)
	}
	line.WriteInk(widget.BlankCells(width-line.Used), look.quiet)
	return line.String()
}

// sidebarExtras is what a row draws right of the name, and the room that
// leaves the name.
type sidebarExtras struct {
	filter   bool
	pill     string
	margin   int
	width    int
	nameRoom int
}

// sidebarExtrasOf fits the filter mark and the unread pill into the end
// cells left of the close affordance. The mark is dropped rather than cut
// the name; the pill only once the name would keep fewer than
// sidebarNameMinCells. A row with either keeps one blank cell before the
// border, or the close affordance's own space.
func sidebarExtrasOf(row SidebarRow, end int, closing bool) sidebarExtras {
	extras := sidebarExtras{filter: row.Filtered}
	if row.Unread > 0 {
		extras.pill = " " + unreadLabel(row.Unread) + " "
	}
	name := 1 + termtext.Width(row.Name)
	for {
		extras.width, extras.margin = 0, 0
		if extras.filter {
			extras.width += len(sidebarFilterMark)
		}
		if extras.pill != "" {
			extras.width += 1 + len(extras.pill)
		}
		if extras.width > 0 && !closing {
			extras.margin = 1
		}
		extras.width += extras.margin
		extras.nameRoom = end - sidebarPrefixCells - extras.width
		switch {
		case extras.filter && extras.nameRoom < name:
			extras.filter = false
		case extras.pill != "" && extras.nameRoom < min(name, sidebarNameMinCells):
			extras.pill = ""
		default:
			return extras
		}
	}
}

// unreadLabel is an unread count as the pill spells it: "3", or "99+" past
// sidebarUnreadCap.
func unreadLabel(count int) string {
	if count > sidebarUnreadCap {
		return strconv.Itoa(sidebarUnreadCap) + "+"
	}
	return strconv.Itoa(count)
}

// writeSidebarName writes "#name" into room cells, cut with Ellipsis. A
// room under two cells drops the name whole.
func writeSidebarName(line *widget.StyledLine, name string, room int, ink widget.Ink) {
	if room < 2 {
		return
	}
	line.WriteInk("#", ink)
	line.WriteInk(widget.Cut(name, room-1), ink)
}

// Hint paints the sidebar's footer on exactly width cells:
// " keys  description", muted, the keys bold. A description that does not
// fit is cut with Ellipsis; the hint is "" when it would keep fewer than
// sidebarHintMinCells of it.
func (inks *SidebarInks) Hint(keys, description string, width int) string {
	const gap = "  "
	room := width - 1 - termtext.Width(keys) - len(gap)
	if keys == "" || room < min(termtext.Width(description), sidebarHintMinCells) {
		return ""
	}
	line := widget.StyledLine{Width: width, Background: inks.plain.background}
	line.Grow(width + len(keys) + len(description) + 5*sidebarRunBytes)
	line.WriteInk(" ", inks.hint)
	line.WriteInk(keys, inks.hintKeys)
	line.WriteInk(gap, inks.hint)
	line.WriteInk(widget.Cut(description, room), inks.hint)
	line.WriteInk(widget.BlankCells(width-line.Used), inks.hint)
	return line.String()
}
