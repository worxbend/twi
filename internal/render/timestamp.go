package render

import (
	"fmt"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// humanizeDuration renders an age at one significant unit ("3mo", "5d",
// "2h"). Chat metadata only needs a sense of scale, and a single short unit
// keeps the header from crowding out the message.
func humanizeDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d.Hours()/(24*30)))
	default:
		return fmt.Sprintf("%dy", int(d.Hours()/(24*365)))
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
// for the first minute, then "Nm" - humanizeDuration's format for its own
// under-an-hour case, kept separate because that function only fires past a
// courtesy no-claims floor this one does not need.
func relativeMessageAge(age time.Duration) string {
	minutes := int(age.Minutes())
	if minutes <= 0 {
		return "now"
	}
	return fmt.Sprintf("%dm", minutes)
}

// TimeDependentKey is the clock-dependent text of one rendered message: the
// timestamp label plus the follow and seen ages. A row cache keys on this
// instead of Now, so a minute passing misses only rows whose text changed.
// It has to stay in step with timestampText and authorMetaFragments.
func TimeDependentKey(msg twitch.ChatMessage, meta AuthorMeta) string {
	return timestampText(msg.Timestamp, meta.Now) + "\x00" + strings.Join(authorTimeParts(meta), "\x00")
}
