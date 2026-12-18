package render

import (
	"fmt"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// TestMinuteShiftMatchesTimestampWidths holds the window MinuteShift checks
// first to the widths themselves: it may rule a timestamp out only when the
// label is as wide at both minutes. The ages straddle "now", "1m" and the
// clock time by a nanosecond, in both directions, from zero minutes too.
func TestMinuteShiftMatchesTimestampWidths(t *testing.T) {
	base := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	nows := []time.Time{
		{}, base, base.Add(time.Minute), base.Add(-time.Minute), base.Add(4 * time.Minute),
		base.Add(5 * time.Minute), base.Add(time.Hour),
	}
	var stamps []time.Time
	for _, now := range nows[1:] {
		for _, edge := range []time.Duration{0, time.Minute, relativeTimestampWindow} {
			for _, nudge := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
				stamps = append(stamps, now.Add(-edge+nudge))
			}
		}
	}
	for age := -10 * time.Minute; age <= 70*time.Minute; age += 7 * time.Second {
		stamps = append(stamps, base.Add(-age))
	}
	stamps = append(stamps, time.Time{})
	for _, oldNow := range nows {
		for _, newNow := range nows {
			shift := NewMinuteShift(oldNow, newNow)
			for _, stamp := range stamps {
				want := timestampCellWidth(stamp, oldNow) != timestampCellWidth(stamp, newNow)
				if got := shift.TimestampWidthChanged(stamp); got != want {
					t.Fatalf("NewMinuteShift(%s, %s).TimestampWidthChanged(%s) = %t, want %t", oldNow, newNow, stamp, got, want)
				}
			}
		}
	}
}

// TestLabelWidthsMatchDrawnText holds the label widths SameWidths compares
// to the text the labels draw.
func TestLabelWidthsMatchDrawnText(t *testing.T) {
	check := func(label fmt.Stringer, width int) {
		t.Helper()
		text := label.String()
		if width != termtext.Width(text) || width != len(text) {
			t.Fatalf("label %q: width %d, drawn %d cells in %d bytes", text, width, termtext.Width(text), len(text))
		}
	}
	for unit := 1; unit < len(ageUnits); unit++ {
		for count := range 400 {
			label := ageLabel{count: int16(count), unit: uint8(unit)}
			check(label, label.width())
		}
	}
	if (ageLabel{}).width() != 0 {
		t.Fatal("no age has a width")
	}
	for minutes := range 24 * 60 {
		label := stampLabel{minutes: int16(minutes)}
		check(label, label.width())
	}
	for minutes := range 5 {
		label := stampLabel{minutes: int16(minutes), relative: true}
		check(label, label.width())
	}
	missing := stampLabel{minutes: -1}
	check(missing, missing.width())
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for age := -time.Minute; age <= 10*time.Minute; age += 10 * time.Second {
		if got, want := timestampCellWidth(now.Add(-age), now), stampLabelOf(now.Add(-age), now).width(); got != want {
			t.Fatalf("age %s: timestampCellWidth = %d, label width %d", age, got, want)
		}
	}
}

// minuteCase is one message drawn at two minutes, as a viewport sees it when
// the clock moves between them.
type minuteCase struct {
	opts Options
	msg  twitch.ChatMessage
	meta AuthorMeta
	step time.Duration
}

// fastRowCountUnchanged is the check chatViewport.refreshMetaBucket makes
// before it renders a message again. A grouped header that draws author meta
// keeps its rows when every clock label keeps its width. Any other row first
// rules out timestamps that keep their width, then, inline, asks
// RowCountUnchangedAcrossMinute of the rows drawn at the old minute.
func fastRowCountUnchanged(c minuteCase, oldRows []Row, oldMeta, newMeta AuthorMeta) (unchanged, ruledOutByLabel bool) {
	if c.opts.RendersAuthorMeta() {
		same := TimeKeyOf(c.msg, oldMeta).SameWidths(TimeKeyOf(c.msg, newMeta))
		return same, same
	}
	if !NewMinuteShift(oldMeta.Now, newMeta.Now).TimestampWidthChanged(c.msg.Timestamp) {
		return true, true
	}
	if c.opts.layout() == display.LayoutGrouped {
		return false, false
	}
	return RowCountUnchangedAcrossMinute(oldRows, c.opts.Width, c.msg.Timestamp, newMeta.Now), false
}

// TestFastRowCountCheckAgreesWithFullRender is the table the minute-boundary
// shortcut stands on. Messages, inline and grouped, at widths where headers
// and bodies wrap, move a minute forward and back, and jump an hour, with
// timestamps and follow and seen ages placed so each move crosses a unit or
// digit-count boundary: "now" to "1m", "4m" to the clock time, "9m" to
// "10m", "59m" to "1h", "9h" to "10h", "23h" to "1d", "9d" to "10d", "29d"
// to "1mo", "11mo" to "1y" and "9y" to "10y". Whenever the fast check says
// a message keeps its row count, rendering it again must agree, and a label
// that keeps its width must never send a row to the full check.
func TestFastRowCountCheckAgreesWithFullRender(t *testing.T) {
	ruledOut, fullChecks, changed := 0, 0, 0
	for _, c := range minuteCases() {
		oldMeta, newMeta := c.meta, c.meta
		oldMeta.Now = minuteCaseNow
		newMeta.Now = minuteCaseNow.Add(c.step)
		oldOpts, newOpts := c.opts, c.opts
		oldOpts.Meta, newOpts.Meta = oldMeta, newMeta
		oldRows, newRows := Rows(c.msg, oldOpts), Rows(c.msg, newOpts)
		unchanged, byLabel := fastRowCountUnchanged(c, oldRows, oldMeta, newMeta)
		name := fmt.Sprintf("%s width=%d msg=%s stamp=%s meta=%+v step=%s",
			c.opts.layout(), c.opts.Width, c.msg.ID, oldMeta.Now.Sub(c.msg.Timestamp), c.meta, c.step)
		if unchanged && len(oldRows) != len(newRows) {
			t.Fatalf("%s: fast check kept %d rows, full render %d", name, len(oldRows), len(newRows))
		}
		if byLabel && c.opts.layout() == display.LayoutInline &&
			!RowCountUnchangedAcrossMinute(oldRows, c.opts.Width, c.msg.Timestamp, newMeta.Now) {
			t.Fatalf("%s: label check kept the rows, RowCountUnchangedAcrossMinute did not", name)
		}
		if byLabel {
			ruledOut++
		} else {
			fullChecks++
		}
		if len(oldRows) != len(newRows) {
			changed++
		}
	}
	if ruledOut == 0 || fullChecks == 0 || changed == 0 {
		t.Fatalf("table too weak: %d ruled out by label width, %d full checks, %d row count changes", ruledOut, fullChecks, changed)
	}
}

// minuteCaseNow is the old minute of every minuteCase.
var minuteCaseNow = time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)

func minuteCases() []minuteCase {
	messages := []twitch.ChatMessage{
		{ID: "short", AuthorLogin: "a", DisplayName: "A", Text: "short"},
		{ID: "unicode", AuthorLogin: "viewer12", DisplayName: "Viewer12", Text: "chat line 1999 with Unicode 視聴者 😀 and representative words wrapping in a narrow pane"},
		{ID: "long-name", AuthorLogin: "longusername_here", DisplayName: "LongUsername_Here", Text: "supercalifragilisticexpialidociousword next"},
		{ID: "lines", AuthorLogin: "alice", DisplayName: "Alice", Text: "line one\nline two with @mention 😀 end"},
	}
	// Timestamps and author ages sit 30 seconds short of a boundary or
	// clear of one, so a minute forward crosses some labels into a new
	// width and moves others within theirs.
	const day, year = 24 * time.Hour, 365 * 24 * time.Hour
	stamps := []time.Duration{0, 30 * time.Second, 90 * time.Second, 4*time.Minute + 30*time.Second, 5*time.Minute + 30*time.Second, 20 * time.Minute}
	ages := []time.Duration{
		10*time.Minute - 30*time.Second, time.Hour - 30*time.Second, 10*time.Hour - 30*time.Second,
		day - 30*time.Second, 10*day - 30*time.Second, 30*day - 30*time.Second, year - 30*time.Second, 10*year - 30*time.Second,
	}
	// One author is only seen, so the seen age alone moves. The other
	// follows, with a role and tenure that make the header wrap, and was
	// seen five minutes ago, so the follow age moves alone.
	metas := []AuthorMeta{{}}
	for _, age := range ages {
		metas = append(metas,
			AuthorMeta{FirstSeen: minuteCaseNow.Add(-age)},
			AuthorMeta{Role: "broadcaster", SubscribedMonths: 12, FollowKnown: true,
				FollowsSince: minuteCaseNow.Add(-age), FirstSeen: minuteCaseNow.Add(-5 * time.Minute)})
	}
	var cases []minuteCase
	for _, layout := range []display.LayoutMode{display.LayoutInline, display.LayoutGrouped} {
		// Inline rows draw no author meta: two authors cover them.
		layoutMetas := metas
		if layout == display.LayoutInline {
			layoutMetas = metas[:2]
		}
		for _, width := range []int{16, 24, 30, 40, 46, 52, 60, 80} {
			opts := DefaultOptions(width)
			opts.Assets = FallbackAssetOptions()
			opts.Layout = layout
			for _, msg := range messages {
				for _, stamp := range stamps {
					msg.Timestamp = minuteCaseNow.Add(-stamp)
					for _, meta := range layoutMetas {
						for _, step := range []time.Duration{time.Minute, -time.Minute, time.Hour} {
							cases = append(cases, minuteCase{opts: opts, msg: msg, meta: meta, step: step})
						}
					}
				}
			}
		}
	}
	return cases
}
