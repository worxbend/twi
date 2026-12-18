package widget

import (
	"slices"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// Activity rows drop decoration as the column narrows: the clock goes
// first, then the glyph, so the text survives. A background channel's tag
// takes at most activityTagMaxCells, and at most a quarter of the row, and
// is dropped when that leaves fewer than activityTagMinCells.
const (
	activityClockMinWidth = 18
	activityGlyphMinWidth = 12
	activityTagMaxCells   = 8
	activityTagMinCells   = 3
)

// activityCut ends activity text that had to be shortened. It is one cell.
const activityCut = "…"

// activityTier is how loud a row is drawn. Loud rows (raids, subs, gifts,
// cheers and other Twitch events) get a bold glyph and a bold actor; plain
// rows (follows, clips, stream status) a colored glyph; quiet rows (joins,
// leaves, channel open/close) are muted throughout.
type activityTier int

const (
	activityQuiet activityTier = iota
	activityPlain
	activityLoud
)

// ActivityRow is one line of the activity column: an entry, or a run of
// adjacent membership entries of one kind in one channel collapsed into a
// summary. Entry is the run's newest entry; Count is how many entries the
// row stands for. Collapsing is view-only: the log keeps every entry.
type ActivityRow struct {
	Entry ActivityEntry
	Count int
}

// ActivityRows appends to dst the newest limit rows of entries, oldest
// first. Adjacent membership entries collapse into one row while their
// channel and Membership match; any other entry, a burst summary included,
// ends the run. It reads entries backward and stops once limit rows are
// built, so a long log costs only the rows shown.
func ActivityRows(dst []ActivityRow, entries []ActivityEntry, limit int) []ActivityRow {
	start := len(dst)
	for end := len(entries) - 1; end >= 0 && len(dst)-start < limit; {
		first := end
		for first > 0 && sameMembershipRun(entries[first-1], entries[end]) {
			first--
		}
		dst = append(dst, ActivityRow{Entry: entries[end], Count: end - first + 1})
		end = first - 1
	}
	slices.Reverse(dst[start:])
	return dst
}

func sameMembershipRun(a, b ActivityEntry) bool {
	return a.Kind == ActivityMembership && b.Kind == ActivityMembership &&
		a.Membership != "" && a.Membership == b.Membership && a.Channel == b.Channel
}

// Text is what the row says: the entry's own text, or "+5 joined" and
// "−3 left" for a collapsed run.
func (r ActivityRow) Text() string {
	if r.Count < 2 {
		return r.Entry.Text
	}
	if r.Entry.Membership == twitch.MembershipPart {
		return "−" + strconv.Itoa(r.Count) + " left"
	}
	return "+" + strconv.Itoa(r.Count) + " joined"
}

// ActivityInks are the styles activity rows draw in, formatted once per
// theme by NewActivityInks.
type ActivityInks struct {
	surface                     string
	muted, text, actor, padding Ink
	marks                       [activityMarkCount]activityMark
}

// activityMark is a row's glyph, with its leading space, the glyph's ink,
// and the row's tier.
type activityMark struct {
	glyph string
	ink   Ink
	tier  activityTier
}

// The marks, one per kind and one per membership kind.
const (
	markOther = iota
	markIRCEvent
	markCheer
	markFollow
	markClip
	markStreamStatus
	markJoin
	markPart
	markMembershipBurst
	activityMarkCount
)

// NewActivityInks formats the activity row styles for tokens: muted clock
// and quiet rows, body text with a bold actor, and a glyph per kind. Loud
// glyphs (Twitch events, cheers) are bold; quiet ones (joins, leaves,
// channel open/close) are muted.
func NewActivityInks(tokens *theme.Tokens) ActivityInks {
	ink := func(color string, bold bool) Ink { return NewInk(color, tokens.Surface, bold) }
	muted := ink(tokens.MutedText, false)
	quiet := func(glyph string) activityMark { return activityMark{glyph, muted, activityQuiet} }
	return ActivityInks{
		surface: tokens.Surface,
		muted:   muted,
		text:    ink(tokens.Text, false),
		actor:   ink(tokens.Text, true),
		padding: ink("", false),
		marks: [activityMarkCount]activityMark{
			markOther:           quiet(" ·"),
			markIRCEvent:        {" ★", ink(tokens.AccentText, true), activityLoud},
			markCheer:           {" ◈", ink(tokens.WarningText, true), activityLoud},
			markFollow:          {" ♥", ink(tokens.SuccessText, false), activityPlain},
			markClip:            {" ✂", ink(tokens.WarningText, false), activityPlain},
			markStreamStatus:    {" ●", ink(tokens.SuccessText, false), activityPlain},
			markJoin:            quiet(" →"),
			markPart:            quiet(" ←"),
			markMembershipBurst: quiet(" ⇄"),
		},
	}
}

// activityMarkOf picks entry's mark.
func activityMarkOf(entry ActivityEntry) int {
	switch entry.Kind {
	case ActivityIRCEvent:
		return markIRCEvent
	case ActivityCheer:
		return markCheer
	case ActivityFollow:
		return markFollow
	case ActivityClip:
		return markClip
	case ActivityStreamStatus:
		return markStreamStatus
	case ActivityMembership:
		switch entry.Membership {
		case twitch.MembershipJoin:
			return markJoin
		case twitch.MembershipPart:
			return markPart
		}
		return markMembershipBurst
	}
	return markOther
}

// ActivityLook is how the activity column paints a row: the theme's inks,
// the content width, and the channel chat shows, whose rows carry no tag.
type ActivityLook struct {
	Inks          *ActivityInks
	Width         int
	ActiveChannel string
}

// Tagged reports whether a row from channel names its channel: it is from a
// channel other than the one chat shows.
func (l ActivityLook) Tagged(channel string) bool {
	return channel != "" && !strings.EqualFold(channel, l.ActiveChannel)
}

// Line paints row on exactly l.Width cells: " HH:MM ◆ #tag text", where
// the glyph and its color say what kind of event it is. tagColor colors the
// channel tag, drawn only on a Tagged row. Text that does not fit ends with
// "…".
func (l ActivityLook) Line(row ActivityRow, tagColor string) string {
	if l.Width <= 0 {
		return ""
	}
	entry, inks := row.Entry, l.Inks
	mark := inks.marks[activityMarkOf(entry)]
	line := StyledLine{Width: l.Width, Background: inks.surface}
	if l.Width >= activityClockMinWidth && !entry.At.IsZero() {
		line.WriteInk(" "+entry.At.Local().Format("15:04"), inks.muted)
	}
	if l.Width >= activityGlyphMinWidth {
		line.WriteInk(mark.glyph, mark.ink)
	}
	if l.Tagged(entry.Channel) {
		if tag := activityTag(entry.Channel, l.Width); tag != "" {
			line.WriteInk(tag, NewInk(tagColor, inks.surface, false))
		}
	}
	text, actor := inks.text, ""
	switch mark.tier {
	case activityQuiet:
		text = inks.muted
	case activityLoud:
		actor = entry.Actor
	}
	writeActivityText(&line, row.Text(), actor, text, inks.actor)
	line.WriteInk(BlankCells(l.Width-line.Used), inks.padding)
	return line.String()
}

// activityTag is " #channel" cut to the tag's share of a width-cell row,
// ending a cut with "…", or "" when the row cannot spare
// activityTagMinCells.
func activityTag(channel string, width int) string {
	cells := min(activityTagMaxCells, width/4)
	if cells < activityTagMinCells {
		return ""
	}
	tag := " #" + channel
	if termtext.Width(tag) <= cells+1 {
		return tag
	}
	return termtext.Take(tag, cells) + activityCut
}

// writeActivityText writes a space and text into the rest of line, in ink,
// and actor in actorInk where text names it. Text that does not fit is cut,
// with trailing spaces trimmed, and ends with "…"; a line with no room for a
// space and the "…" drops the text whole.
func writeActivityText(line *StyledLine, text, actor string, ink, actorInk Ink) {
	room := line.Width - line.Used
	if room < 2 {
		return
	}
	spaced := " " + text
	kept, cut := spaced, ""
	if termtext.Width(spaced) > room {
		prefix := termtext.Take(spaced, room-1)
		kept, cut = prefix[:1+len(strings.TrimRight(prefix[1:], " "))], activityCut
	}
	if at := strings.Index(spaced, actor); actor != "" && at >= 0 && at < len(kept) {
		end := min(at+len(actor), len(kept))
		line.WriteInk(kept[:at], ink)
		line.WriteInk(kept[at:end], actorInk)
		kept = kept[end:]
	}
	line.WriteInk(kept, ink)
	line.WriteInk(cut, ink)
}

// BlankCells is n spaces, sliced from a constant for the widths a side
// column takes.
func BlankCells(n int) string {
	const blanks = "                                                                "
	if n <= 0 {
		return ""
	}
	if n <= len(blanks) {
		return blanks[:n]
	}
	return strings.Repeat(" ", n)
}
