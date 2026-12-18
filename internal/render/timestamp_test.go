package render

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func TestTimestampTextUsesRelativeAgeWithinFiveMinutes(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name string
		age  time.Duration
		want string
	}{
		{"just sent", 0, "now"},
		{"thirty seconds", 30 * time.Second, "now"},
		{"two minutes", 2 * time.Minute, "2m"},
		{"just under the window", 4*time.Minute + 59*time.Second, "4m"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := timestampText(now.Add(-test.age), now)
			if got != test.want {
				t.Fatalf("timestampText(age=%s) = %q, want %q", test.age, got, test.want)
			}
		})
	}
}

func TestTimeKeyFollowsRenderedText(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	later := now.Add(61 * time.Second)
	old := twitch.ChatMessage{Timestamp: now.Add(-2 * time.Hour)}
	recent := twitch.ChatMessage{Timestamp: now.Add(-2 * time.Minute)}
	if timeKeyOf(old.Timestamp, &AuthorMeta{Now: now}) != timeKeyOf(old.Timestamp, &AuthorMeta{Now: later}) {
		t.Fatal("hour-old timestamp changed across a minute")
	}
	if timeKeyOf(recent.Timestamp, &AuthorMeta{Now: now}) == timeKeyOf(recent.Timestamp, &AuthorMeta{Now: later}) {
		t.Fatal("two-minute-old timestamp did not change across a minute")
	}
	followed := AuthorMeta{FollowKnown: true, FollowsSince: now.Add(-72 * time.Hour), Now: now}
	followedLater := followed
	followedLater.Now = later
	if timeKeyOf(old.Timestamp, &followed) != timeKeyOf(old.Timestamp, &followedLater) {
		t.Fatal("day-scale follow age changed across a minute")
	}
	minutes := AuthorMeta{FollowKnown: true, FollowsSince: now.Add(-30 * time.Minute), Now: now}
	minutesLater := minutes
	minutesLater.Now = later
	if timeKeyOf(old.Timestamp, &minutes) == timeKeyOf(old.Timestamp, &minutesLater) {
		t.Fatal("minute-scale follow age did not change across a minute")
	}
}

// TestTimeKeyMatchesDrawnText sweeps the clock over a recent message and an
// author whose ages cross a unit: two keys are equal exactly when the time
// text drawn for them is. A zero Now and a missing timestamp are included.
func TestTimeKeyMatchesDrawnText(t *testing.T) {
	start := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	type drawn struct {
		key  TimeKey
		text string
	}
	var samples []drawn
	for _, sent := range []time.Time{{}, start} {
		msg := twitch.ChatMessage{Timestamp: sent}
		meta := AuthorMeta{FollowKnown: true, FollowsSince: start.Add(-50 * time.Minute), FirstSeen: start.Add(-58 * time.Minute)}
		for step := -1; step < 400; step++ {
			meta.Now = time.Time{}
			if step >= 0 {
				meta.Now = start.Add(time.Duration(step) * 20 * time.Second)
			}
			text := timestampText(msg.Timestamp, meta.Now) + "|" + authorMetaText(meta)
			samples = append(samples, drawn{key: timeKeyOf(msg.Timestamp, &meta), text: text})
		}
	}
	for i, a := range samples {
		for _, b := range samples[i+1:] {
			if (a.key == b.key) != (a.text == b.text) {
				t.Fatalf("keys equal=%v for drawn text %q and %q", a.key == b.key, a.text, b.text)
			}
		}
	}
}

func TestTimestampTextFallsBackToClockTimeAtAndPastTheWindow(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.Local)
	for _, test := range []struct {
		name string
		age  time.Duration
	}{
		{"exactly five minutes", 5 * time.Minute},
		{"an hour", time.Hour},
		{"a day", 24 * time.Hour},
	} {
		t.Run(test.name, func(t *testing.T) {
			timestamp := now.Add(-test.age)
			got := timestampText(timestamp, now)
			want := timestamp.Local().Format("15:04")
			if got != want {
				t.Fatalf("timestampText(age=%s) = %q, want clock time %q", test.age, got, want)
			}
		})
	}
}

// TestTimestampTextClockMatchesTimeFormat holds the clock label to the
// "15:04" layout for every minute of a local day.
func TestTimestampTextClockMatchesTimeFormat(t *testing.T) {
	day := time.Date(2026, 8, 1, 0, 0, 30, 0, time.Local)
	for minute := range 24 * 60 {
		at := day.Add(time.Duration(minute) * time.Minute)
		if got, want := timestampText(at, time.Time{}), at.Format("15:04"); got != want {
			t.Fatalf("timestampText(%v) = %q, want %q", at, got, want)
		}
	}
}

func TestTimestampTextIgnoresFutureAndMissingNow(t *testing.T) {
	timestamp := time.Date(2026, 8, 1, 12, 0, 0, 0, time.Local)

	// A timestamp after "now" (clock skew, or a caller with no real "now")
	// is not a sensible age to render relatively.
	if got, want := timestampText(timestamp, timestamp.Add(-time.Minute)), timestamp.Local().Format("15:04"); got != want {
		t.Fatalf("timestampText(future now) = %q, want clock time %q", got, want)
	}
	// A zero "now" means the caller had no clock context at all (e.g. the
	// timestampWidth budget measurement) - always the clock time, never "now".
	if got, want := timestampText(timestamp, time.Time{}), timestamp.Local().Format("15:04"); got != want {
		t.Fatalf("timestampText(zero now) = %q, want clock time %q", got, want)
	}
	if got := timestampText(time.Time{}, timestamp); got != "--:--" {
		t.Fatalf("timestampText(zero timestamp) = %q, want \"--:--\"", got)
	}
}

func TestRowsShowRelativeTimestampForARecentMessage(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	msg := twitch.ChatMessage{
		Timestamp:   now.Add(-90 * time.Second),
		AuthorLogin: "alice",
		DisplayName: "Alice",
		Type:        twitch.MessageTypeChat,
		Text:        "hello",
	}
	opts := DefaultOptions(80)
	opts.Meta = AuthorMeta{Now: now}

	row := rowsToPlain(Rows(msg, opts))[0]
	if !strings.Contains(row, "1m ") {
		t.Fatalf("row = %q, want the relative age \"1m\"", row)
	}
	if strings.Contains(row, now.Add(-90*time.Second).Local().Format("15:04")) {
		t.Fatalf("row = %q, want no clock time for a recent message", row)
	}
}

func TestRowsShowClockTimestampForAnOldMessage(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	sentAt := now.Add(-90 * time.Minute)
	msg := twitch.ChatMessage{
		Timestamp:   sentAt,
		AuthorLogin: "alice",
		DisplayName: "Alice",
		Type:        twitch.MessageTypeChat,
		Text:        "hello",
	}
	opts := DefaultOptions(80)
	opts.Meta = AuthorMeta{Now: now}

	row := rowsToPlain(Rows(msg, opts))[0]
	if want := sentAt.Local().Format("15:04"); !strings.Contains(row, want) {
		t.Fatalf("row = %q, want the clock time %q", row, want)
	}
}

// TestRowsWithZeroNowShowClockTime covers UI-026: render has no hidden clock,
// so a caller that leaves Meta.Now zero gets the clock time even for a
// message sent a moment ago.
func TestRowsWithZeroNowShowClockTime(t *testing.T) {
	sentAt := time.Now().Add(-90 * time.Second)
	msg := twitch.ChatMessage{
		Timestamp:   sentAt,
		AuthorLogin: "alice",
		DisplayName: "Alice",
		Type:        twitch.MessageTypeChat,
		Text:        "hello",
	}

	row := rowsToPlain(Rows(msg, DefaultOptions(80)))[0]
	if want := sentAt.Local().Format("15:04"); !strings.Contains(row, want+" ") {
		t.Fatalf("row = %q, want the clock time %q", row, want)
	}
}

// TestInlineRowsKeepTheirShapeAcrossMinutes pins the fixed-width inline
// clock: whatever the timestamp draws ("now", "4m", "15:04"), a message keeps
// its row count and every row its width, so the text column does not move
// when a relative age turns into a clock time, on a group's first message and
// on its continuations alike.
func TestInlineRowsKeepTheirShapeAcrossMinutes(t *testing.T) {
	base := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	messages := []twitch.ChatMessage{
		{ID: "1", AuthorLogin: "a", DisplayName: "A", Text: "short"},
		{ID: "2", AuthorLogin: "viewer12", DisplayName: "Viewer12", Text: "chat line 1999 with Unicode 視聴者 😀 and representative words wrapping in a narrow pane"},
		{ID: "3", AuthorLogin: "longusername_here", DisplayName: "LongUsername_Here", Text: "supercalifragilisticexpialidociousword next"},
		{ID: "4", AuthorLogin: "alice", DisplayName: "Alice", Text: "line one\nline two with @mention 😀 end"},
	}
	ages := []time.Duration{10 * time.Second, 90 * time.Second, 4*time.Minute + 30*time.Second, 20 * time.Minute}
	steps := []time.Duration{61 * time.Second, -61 * time.Second, 5 * time.Minute}
	for _, width := range []int{8, 16, 24, 32, 48, 60, 78, 100} {
		for _, continues := range []bool{false, true} {
			opts := DefaultOptions(width)
			opts.Assets = FallbackAssetOptions()
			opts.ContinuesGroup = continues
			for _, msg := range messages {
				for _, age := range ages {
					msg.Timestamp = base.Add(-age)
					oldOpts := opts
					oldOpts.Meta.Now = base
					oldRows := Rows(msg, oldOpts)
					for _, step := range steps {
						newOpts := opts
						newOpts.Meta.Now = base.Add(step)
						newRows := Rows(msg, newOpts)
						if !slices.Equal(rowWidths(oldRows), rowWidths(newRows)) {
							t.Fatalf("width=%d continues=%v msg=%s age=%s step=%s: row widths %v became %v",
								width, continues, msg.ID, age, step, rowWidths(oldRows), rowWidths(newRows))
						}
					}
				}
			}
		}
	}
}

func rowWidths(rows []Row) []int {
	widths := make([]int, len(rows))
	for i, row := range rows {
		widths[i] = row.Width()
	}
	return widths
}
