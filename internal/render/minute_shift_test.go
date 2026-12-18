package render

import (
	"fmt"
	"reflect"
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

// TestLabelWidthsMatchDrawnText holds the label widths sameWidthsAt compares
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

// labelsKeepWidths reports whether every clock label c draws keeps its
// width from oldMeta to newMeta: the first of KeepsRowCount's checks, which
// needs no layout arithmetic.
func labelsKeepWidths(c minuteCase, oldMeta, newMeta AuthorMeta) bool {
	if !c.opts.RendersAuthorMeta() {
		oldMeta, newMeta = AuthorMeta{Now: oldMeta.Now}, AuthorMeta{Now: newMeta.Now}
	}
	return timeKeyOf(c.msg.Timestamp, &oldMeta).sameWidthsAt(c.msg.Timestamp, &newMeta)
}

// TestFastRowCountCheckAgreesWithFullRender is the table the minute-boundary
// shortcut stands on. Messages, inline and grouped, at widths where headers
// and bodies wrap, move a minute forward and back, and jump an hour, with
// timestamps and follow and seen ages placed so each move crosses a unit or
// digit-count boundary: "now" to "1m", "4m" to the clock time, "9m" to
// "10m", "59m" to "1h", "9h" to "10h", "23h" to "1d", "9d" to "10d", "29d"
// to "1mo", "11mo" to "1y" and "9y" to "10y". Whenever KeepsRowCount says a
// message keeps its row count, rendering it again must agree, and whenever
// Retime redraws a header in place it must draw exactly the rows Rows does.
// A label that keeps its width must never fail KeepsRowCount, and some
// headers must keep their count only because they fit on one row. Inline
// rows, continuations among them, must keep their count at every move.
func TestFastRowCountCheckAgreesWithFullRender(t *testing.T) {
	ruledOut, fitted, changed, retimed := 0, 0, 0, 0
	for _, c := range minuteCases() {
		oldMeta, newMeta := c.meta, c.meta
		oldMeta.Now = minuteCaseNow
		newMeta.Now = minuteCaseNow.Add(c.step)
		oldOpts, newOpts := c.opts, c.opts
		oldOpts.Meta, newOpts.Meta = oldMeta, newMeta
		oldRows, newRows := Rows(c.msg, oldOpts), Rows(c.msg, newOpts)
		was := AuthorKeyOf(c.msg, oldOpts)
		keeps, byLabel := KeepsRowCount(&c.msg, &newOpts, was), labelsKeepWidths(c, oldMeta, newMeta)
		name := fmt.Sprintf("%s width=%d msg=%s stamp=%s meta=%+v step=%s",
			c.opts.layout(), c.opts.Width, c.msg.ID, oldMeta.Now.Sub(c.msg.Timestamp), c.meta, c.step)
		switch {
		case keeps && len(oldRows) != len(newRows):
			t.Fatalf("%s: KeepsRowCount kept %d rows, full render %d", name, len(oldRows), len(newRows))
		case byLabel && !keeps:
			t.Fatalf("%s: every label kept its width, but KeepsRowCount sent the header to a full render", name)
		case c.opts.layout() == display.LayoutInline && !keeps:
			t.Fatalf("%s: an inline row failed KeepsRowCount", name)
		case byLabel:
			ruledOut++
		case keeps:
			fitted++
		}
		if len(oldRows) != len(newRows) {
			changed++
		}
		if rows, ok := Retime(oldRows, c.msg, newOpts, was); ok {
			retimed++
			if !reflect.DeepEqual(rows, newRows) {
				t.Fatalf("%s: Retime drew\n%#v\nRows drew\n%#v", name, rows, newRows)
			}
		}
	}
	if ruledOut == 0 || fitted == 0 || changed == 0 || retimed == 0 {
		t.Fatalf("table too weak: %d ruled out by label width, %d kept by fitting one row, %d row count changes, %d retimed",
			ruledOut, fitted, changed, retimed)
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
		{ID: "badges", AuthorLogin: "modguy", DisplayName: "視聴者", Text: "badged", Badges: []twitch.Badge{
			{SetID: "moderator", ID: "1"}, {SetID: "subscriber", ID: "12", Info: "13"},
		}},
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
			// An inline continuation draws the clock too, without the name.
			opts.ContinuesGroup = layout == display.LayoutInline && width%3 == 0
			// Logins beside names and text badges widen some headers.
			opts.FullUsername = width%4 == 0
			if width%20 == 0 {
				opts.Badges = display.BadgeModeText
			}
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
