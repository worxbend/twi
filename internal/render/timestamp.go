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

// humanizeDuration renders an age at one significant unit ("3mo", "5d",
// "2h"). Chat metadata only needs a sense of scale, and a single short unit
// keeps the header from crowding out the message.
func humanizeDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Hour:
		return appendDurationUnit(int64(d/time.Minute), "m")
	case d < 24*time.Hour:
		return appendDurationUnit(int64(d/time.Hour), "h")
	case d < 30*24*time.Hour:
		return appendDurationUnit(int64(d/(24*time.Hour)), "d")
	case d < 365*24*time.Hour:
		return appendDurationUnit(int64(d/(30*24*time.Hour)), "mo")
	default:
		return appendDurationUnit(int64(d/(365*24*time.Hour)), "y")
	}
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
func timestampText(timestamp, now time.Time) string {
	if timestamp.IsZero() {
		return "--:--"
	}
	if !now.IsZero() {
		if age := now.Sub(timestamp); age >= 0 && age < relativeTimestampWindow {
			return relativeMessageAge(age)
		}
	}
	return timestamp.Local().Format("15:04")
}

// relativeMessageAge renders an age under relativeTimestampWindow as "now"
// for the first minute, then "Nm". It differs from humanizeDuration only in
// printing "now" under one minute.
func relativeMessageAge(age time.Duration) string {
	minutes := int64(age / time.Minute)
	if minutes <= 0 {
		return "now"
	}
	return appendDurationUnit(minutes, "m")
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

// TimestampWidthChanged reports whether timestampText's cell width differs
// between oldNow and newNow. "1m".."4m" share width 2, so transitions between
// them cannot change row wrapping.
func TimestampWidthChanged(timestamp, oldNow, newNow time.Time) bool {
	return timestampCellWidth(timestamp, oldNow) != timestampCellWidth(timestamp, newNow)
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

// TimeDependentKey is the clock-dependent text of one rendered message: the
// timestamp label plus the follow and seen ages. A row cache keys on this
// instead of Now, so a minute passing misses only rows whose text changed.
// It has to stay in step with timestampText and authorMetaFragments.
func TimeDependentKey(msg twitch.ChatMessage, meta AuthorMeta) string {
	ts := timestampText(msg.Timestamp, meta.Now)
	parts := authorTimeParts(meta)
	if len(parts) == 0 {
		return ts
	}
	return ts + "\x00" + strings.Join(parts, "\x00")
}
