package render

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

func appendDurationUnit(n int64, unit string) string {
	var buf [24]byte
	b := strconv.AppendInt(buf[:0], n, 10)
	b = append(b, unit...)
	return string(b)
}

// ageLabel is an age as authorTimeParts draws it, unformatted: count of
// ageUnits[unit]. The zero value, with no unit, is no age at all. Both
// fields are small so a TimeKey keeps a row cache entry compact: a
// time.Duration is at most 292 years.
type ageLabel struct {
	count int16
	unit  uint8
}

// ageUnits names ageLabel.unit: minutes, hours, days, months, and years
// from 1 up, as ageOf picks them. 0 is no age.
var ageUnits = [...]string{"", "m", "h", "d", "mo", "y"}

// ageOf rounds d down to one significant unit ("3mo", "5d", "2h"). Chat
// metadata only needs a sense of scale, and a single short unit keeps the
// header from crowding out the message.
func ageOf(d time.Duration) ageLabel {
	d = max(d, 0)
	switch {
	case d < time.Hour:
		return ageLabel{int16(d / time.Minute), 1}
	case d < 24*time.Hour:
		return ageLabel{int16(d / time.Hour), 2}
	case d < 30*24*time.Hour:
		return ageLabel{int16(d / (24 * time.Hour)), 3}
	case d < 365*24*time.Hour:
		return ageLabel{int16(d / (30 * 24 * time.Hour)), 4}
	default:
		return ageLabel{int16(d / (365 * 24 * time.Hour)), 5}
	}
}

func (a ageLabel) String() string { return appendDurationUnit(int64(a.count), ageUnits[a.unit]) }

// width is the cells String draws, all ASCII, or 0 for no age.
func (a ageLabel) width() int {
	if a.unit == 0 {
		return 0
	}
	return decimalWidth(int(a.count)) + len(ageUnits[a.unit])
}

// decimalWidth is how many bytes strconv formats n in.
func decimalWidth(n int) int {
	width := 1
	if n < 0 {
		width, n = 2, -n
	}
	for ; n >= 10; n /= 10 {
		width++
	}
	return width
}

// timestampWidth is the width of a drawn clock plus the space after it. It is
// measured from the renderer's own formatter rather than written out as a
// number, so changing the clock format keeps the prefix budget correct.
var timestampWidth = termtext.Width(timestampText(time.Time{}, time.Time{}) + " ")

// relativeTimestampWindow is how recent a message has to be for
// timestampText to show its age ("2m") instead of a clock time. Kept short
// deliberately: a relative label is only useful while it still means
// "just now" at a glance, and past this window a clock time is the more
// useful, and more stable, thing to have scrolled past.
const relativeTimestampWindow = 5 * time.Minute

// timestampText renders when a message arrived: how long ago, for a message
// less than relativeTimestampWindow old, or the clock time it was sent at
// otherwise. now is the caller's already-quantized clock (see
// AuthorMeta.Now) - a zero now (no caller context) always falls back to the
// clock time, both because that is the useful answer for a timestamp nobody
// can date relative to anything, and to keep width-budget measurements like
// timestampWidth deterministic.
//
// A relative age reads "now" for the first minute, then "Nm". It differs
// from an ageLabel only in printing "now" under one minute.
func timestampText(timestamp, now time.Time) string {
	return stampLabelOf(timestamp, now).String()
}

// stampLabel is what timestampText draws, unformatted. A relative label
// holds the message's age in whole minutes; a clock label holds the local
// minute of the day it was sent. A missing timestamp holds -1.
type stampLabel struct {
	minutes  int16
	relative bool
}

// String formats the label: "--:--", "now", "Nm", or the "15:04" clock.
func (l stampLabel) String() string {
	switch {
	case l.minutes < 0:
		return "--:--"
	case l.relative && l.minutes == 0:
		return "now"
	case l.relative:
		return appendDurationUnit(int64(l.minutes), "m")
	}
	hour, minute := l.minutes/60, l.minutes%60
	clock := [5]byte{byte('0' + hour/10), byte('0' + hour%10), ':', byte('0' + minute/10), byte('0' + minute%10)}
	return string(clock[:])
}

// width is the cells String draws, all ASCII: the "--:--" and "15:04" forms
// are five.
func (l stampLabel) width() int {
	switch {
	case !l.relative:
		return 5
	case l.minutes == 0:
		return len("now")
	}
	return decimalWidth(int(l.minutes)) + len("m")
}

func stampLabelOf(timestamp, now time.Time) stampLabel {
	if timestamp.IsZero() {
		return stampLabel{minutes: -1}
	}
	if !now.IsZero() {
		if age := now.Sub(timestamp); age >= 0 && age < relativeTimestampWindow {
			return stampLabel{minutes: int16(age / time.Minute), relative: true}
		}
	}
	hour, minute, _ := timestamp.Local().Clock()
	return stampLabel{minutes: int16(hour*60 + minute)}
}

func timestampCellWidth(timestamp, now time.Time) int {
	if timestamp.IsZero() {
		return 5
	}
	if !now.IsZero() {
		if age := now.Sub(timestamp); age >= 0 && age < relativeTimestampWindow {
			if age < time.Minute {
				return 3
			}
			return 2
		}
	}
	return 5
}

// MinuteShift is the chat clock moving from one minute to another. Only a
// timestamp relative at one of the two, less than relativeTimestampWindow
// old, can be drawn at another width; every other one shows "--:--" or its
// clock time at both. The shift keeps the bounds of those two windows, so
// ruling out an older message takes two comparisons.
type MinuteShift struct {
	oldNow, newNow time.Time
	// after and through bound the windows: a timestamp after `after` and
	// not after `through` may be relative. relative is false when both
	// minutes are zero, which dates nothing relative to them.
	after, through time.Time
	relative       bool
}

// NewMinuteShift is the move from oldNow to newNow, in either direction.
func NewMinuteShift(oldNow, newNow time.Time) MinuteShift {
	shift := MinuteShift{oldNow: oldNow, newNow: newNow}
	for _, now := range [...]time.Time{oldNow, newNow} {
		if now.IsZero() {
			continue
		}
		if after := now.Add(-relativeTimestampWindow); !shift.relative || after.Before(shift.after) {
			shift.after = after
		}
		if !shift.relative || now.After(shift.through) {
			shift.through = now
		}
		shift.relative = true
	}
	return shift
}

// TimestampWidthChanged reports whether timestampText's cell width for
// timestamp differs between the two minutes. "1m".."4m" share width 2, so
// moving between them cannot change row wrapping.
func (s MinuteShift) TimestampWidthChanged(timestamp time.Time) bool {
	if !s.relative || !timestamp.After(s.after) || timestamp.After(s.through) {
		return false
	}
	return timestampCellWidth(timestamp, s.oldNow) != timestampCellWidth(timestamp, s.newNow)
}

// RowCountUnchangedAcrossMinute reports whether cached LayoutInline rows
// rendered at an earlier minute are guaranteed to keep the same row count at
// newNow. Callers must invoke it only when Settings, ContinuesGroup, and
// Deleted match the cached rows.
func RowCountUnchangedAcrossMinute(rows []Row, width int, timestamp, newNow time.Time) bool {
	if len(rows) == 0 {
		return false
	}
	if width <= 0 {
		width = defaultWidth
	} else if width < MinimumWidth {
		width = MinimumWidth
	}
	cachedW := cachedTimestampWidth(rows[0])
	if cachedW < 0 {
		return true
	}
	delta := timestampCellWidth(timestamp, newNow) - cachedW
	if delta == 0 {
		return true
	}
	if len(rows) == 1 {
		return delta < 0 || rows[0].Width()+delta < width
	}
	indent, ok := uniformContinuationIndent(rows, width)
	if !ok || indent+delta <= 0 || indent+delta >= width {
		return false
	}
	if delta > 0 {
		for _, row := range rows {
			if row.Width()+delta > width {
				return false
			}
		}
		return true
	}
	return negativeDeltaKeepsBreaks(rows, width, delta)
}

func cachedTimestampWidth(row Row) int {
	for _, f := range row.Fragments {
		if f.Kind == FragmentTimestamp {
			return len(f.Text) - 1
		}
	}
	return -1
}

func uniformContinuationIndent(rows []Row, width int) (int, bool) {
	indent := -1
	for _, row := range rows[1:] {
		if len(row.Fragments) < 2 || row.Fragments[0].Kind != FragmentText {
			return 0, false
		}
		text := row.Fragments[0].Text
		if len(text) == 0 || strings.TrimLeft(text, " ") != "" {
			return 0, false
		}
		if indent < 0 {
			indent = len(text)
		} else if len(text) != indent {
			return 0, false
		}
	}
	if indent <= 0 || indent == width/2 {
		return 0, false
	}
	return indent, true
}

func negativeDeltaKeepsBreaks(rows []Row, width, delta int) bool {
	for i := 0; i < len(rows)-1; i++ {
		if !rowEndsAtBreakBoundary(rows[i]) {
			return false
		}
		nextW := firstContinuationUnitWidth(rows[i+1])
		if nextW <= 0 || rows[i].Width()+delta+nextW <= width {
			return false
		}
	}
	return true
}

func rowEndsAtBreakBoundary(row Row) bool {
	if len(row.Fragments) == 0 {
		return false
	}
	last := row.Fragments[len(row.Fragments)-1]
	if last.Atomic() || last.WidthCells > 0 {
		return true
	}
	return strings.HasSuffix(last.Text, " ")
}

func firstContinuationUnitWidth(row Row) int {
	if len(row.Fragments) < 2 {
		return 0
	}
	f := row.Fragments[1]
	if f.Atomic() || f.WidthCells > 0 {
		return f.Width()
	}
	if idx := strings.IndexFunc(f.Text, unicode.IsSpace); idx >= 0 {
		return termtext.Width(f.Text[:idx])
	}
	return termtext.Width(f.Text)
}

// TimeKey identifies the clock-dependent text of one rendered message: the
// timestamp label plus the follow and seen ages. Equal keys draw equal text,
// so a row cache compares keys instead of Now, and a minute passing misses
// only rows whose text changed. A key is comparable and building one does
// not allocate. Role, tenure, and whether a follow is known do not depend
// on the clock; a cache keys on those itself.
type TimeKey struct {
	stamp        stampLabel
	follow, seen ageLabel
}

// TimeKeyOf is msg's TimeKey under meta. It holds the labels timestampText
// and authorTimeParts format, so it cannot fall out of step with them.
func TimeKeyOf(msg twitch.ChatMessage, meta AuthorMeta) TimeKey {
	follow, seen := authorAges(meta)
	return TimeKey{stamp: stampLabelOf(msg.Timestamp, meta.Now), follow: follow, seen: seen}
}

// SameWidths reports whether k and other draw each clock-dependent label at
// the same width: the timestamp, and the follow and seen ages, each drawn by
// both keys or by neither. Each label is one word, so text that differs
// only in those labels breaks into words of the same widths, wraps at the
// same places, and fills the same number of rows.
func (k TimeKey) SameWidths(other TimeKey) bool {
	return k.stamp.width() == other.stamp.width() &&
		k.follow.width() == other.follow.width() &&
		k.seen.width() == other.seen.width()
}
