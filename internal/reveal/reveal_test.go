package reveal

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.now = c.now.Add(d)
}

func TestUnitsRevealGraphemesWithoutInvalidUTF8(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	row := render.Row{Fragments: []render.Fragment{{
		Kind: render.FragmentText,
		Text: "e\u0301a😀",
	}}}
	sequence := NewSequence([]render.Row{row}, cfg, now)

	wantFrames := [][]string{
		{""},
		{"e\u0301"},
		{"e\u0301a"},
		{"e\u0301a😀"},
	}
	if got := plainFrame(sequence.Frame()); !reflect.DeepEqual(got, wantFrames[0]) {
		t.Fatalf("initial frame = %#v, want %#v", got, wantFrames[0])
	}
	for i := 1; i < len(wantFrames); i++ {
		if !sequence.Advance(now.Add(time.Duration(i) * time.Millisecond)) {
			t.Fatalf("advance %d did not change frame", i)
		}
		got := plainFrame(sequence.Frame())
		if !reflect.DeepEqual(got, wantFrames[i]) {
			t.Fatalf("frame %d = %#v, want %#v", i, got, wantFrames[i])
		}
		for _, line := range got {
			if !utf8.ValidString(line) {
				t.Fatalf("frame %d contains invalid UTF-8: %q", i, line)
			}
		}
	}
}

func TestSemanticAndStyledFragmentsRevealAsCompleteUnits(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	rows := []render.Row{{Fragments: []render.Fragment{
		{Kind: render.FragmentMention, Text: "@viewer"},
		{Kind: render.FragmentText, Text: " "},
		{Kind: render.FragmentEmoteFallback, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
		{Kind: render.FragmentEmojiFallback, Text: "👨‍👩‍👧‍👦"},
		{Kind: render.FragmentText, Text: "VIP", Style: render.FragmentStyle{Bold: true}},
	}}}
	sequence := NewSequence(rows, cfg, now)

	wantFrames := [][]string{
		{"@viewer"},
		{"@viewer "},
		{"@viewer Kappa"},
		{"@viewer Kappa👨‍👩‍👧‍👦"},
		{"@viewer Kappa👨‍👩‍👧‍👦VIP"},
	}
	for i, want := range wantFrames {
		if !sequence.Advance(now.Add(time.Duration(i+1) * time.Millisecond)) {
			t.Fatalf("advance %d did not change frame", i+1)
		}
		if got := plainFrame(sequence.Frame()); !reflect.DeepEqual(got, want) {
			t.Fatalf("frame %d = %#v, want %#v", i+1, got, want)
		}
	}
}

func TestForegroundOnlyTextPreservesStyleWhileRevealingGraphemes(t *testing.T) {
	units := unitFragments([]render.Row{{Fragments: []render.Fragment{{
		Kind:  render.FragmentText,
		Text:  "ab",
		Style: render.FragmentStyle{Foreground: "#ffffff"},
	}}}})

	if len(units) != 2 {
		t.Fatalf("unit count = %d, want 2 grapheme units", len(units))
	}
	for _, unit := range units {
		if got, want := unit.Style.Foreground, "#ffffff"; got != want {
			t.Fatalf("unit foreground = %q, want %q", got, want)
		}
	}
	if got, want := units[0].Text, "a"; got != want {
		t.Fatalf("first unit text = %q, want %q", got, want)
	}
	if got, want := units[1].Text, "b"; got != want {
		t.Fatalf("second unit text = %q, want %q", got, want)
	}
}

func TestSplitUnitsDoNotKeepTheFragmentsReservedWidth(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	sequence := NewSequence([]render.Row{{Fragments: []render.Fragment{{
		Kind:       render.FragmentText,
		Text:       "abc",
		WidthCells: 12,
	}}}}, cfg, now)

	for i := 1; i < 3; i++ {
		sequence.Advance(now.Add(time.Duration(i) * time.Millisecond))
		fragment := sequence.Frame()[0].Fragments[0]
		if fragment.WidthCells != 0 {
			t.Fatalf("partial fragment %q reserved %d cells, want the reserved width dropped", fragment.Text, fragment.WidthCells)
		}
	}
}

func TestFixedWidthFallbackFramesDoNotCoalesce(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	rows := []render.Row{{Fragments: []render.Fragment{
		{Kind: render.FragmentEmojiFallback, Text: "😀", WidthCells: 2, Ref: twitch.AssetRef{Kind: "emoji", ID: "1f600"}},
		{Kind: render.FragmentEmojiFallback, Text: "😀", WidthCells: 2, Ref: twitch.AssetRef{Kind: "emoji", ID: "1f600"}},
	}}}
	sequence := NewSequence(rows, cfg, now)

	sequence.Advance(now.Add(time.Millisecond))
	if got, want := plainFrame(sequence.Frame()), []string{"😀"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first fixed-width frame = %#v, want %#v", got, want)
	}
	sequence.Advance(now.Add(2 * time.Millisecond))
	frame := sequence.Frame()
	if got, want := plainFrame(frame), []string{"😀😀"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("second fixed-width frame = %#v, want %#v", got, want)
	}
	if got, want := len(frame[0].Fragments), 2; got != want {
		t.Fatalf("frame fragment count = %d, want %d: %#v", got, want, frame[0].Fragments)
	}
}

func TestEmojiPlaceholderAndNativeFallbackRevealConsistently(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC),
		DisplayName: "emoji_fan",
		Type:        twitch.MessageTypeChat,
		Text:        "go 👍🏽 now",
	}
	placeholderOpts := render.DefaultOptions(80)
	placeholderOpts.Assets.ShowAvatars = false
	placeholderOpts.Assets.EmojiWidthCells = 2
	nativeOpts := placeholderOpts
	nativeOpts.Assets.EmojiWidthCells = 0

	placeholderUnits := unitFragments(render.Rows(msg, placeholderOpts))
	nativeUnits := unitFragments(render.Rows(msg, nativeOpts))

	placeholderEmoji := emojiRevealUnits(placeholderUnits)
	nativeEmoji := emojiRevealUnits(nativeUnits)
	if len(placeholderEmoji) != 1 || len(nativeEmoji) != 1 {
		t.Fatalf("emoji units = %d placeholder, %d native; want one each", len(placeholderEmoji), len(nativeEmoji))
	}
	if placeholderEmoji[0].Text != nativeEmoji[0].Text {
		t.Fatalf("emoji texts = %q and %q, want equal", placeholderEmoji[0].Text, nativeEmoji[0].Text)
	}
	if placeholderEmoji[0].Ref.ID != "1f44d-1f3fd" || nativeEmoji[0].Ref.ID != "1f44d-1f3fd" {
		t.Fatalf("emoji refs = %#v and %#v, want normalized key", placeholderEmoji[0].Ref, nativeEmoji[0].Ref)
	}
	if placeholderEmoji[0].WidthCells != 2 {
		t.Fatalf("placeholder emoji width = %d, want fixed width 2", placeholderEmoji[0].WidthCells)
	}
	if nativeEmoji[0].WidthCells != 0 {
		t.Fatalf("native emoji width = %d, want natural width", nativeEmoji[0].WidthCells)
	}
	if len(placeholderUnits) != len(nativeUnits) {
		t.Fatalf("unit counts = %d placeholder, %d native; want equal", len(placeholderUnits), len(nativeUnits))
	}
}

func TestRevealOffModeSkipsUnitSplit(t *testing.T) {
	now := time.Unix(0, 0)
	rows := textRows("abcd")
	off := newSequence(rows, Config{Mode: display.MotionOff}.resolve(), now)
	if !off.Done() {
		t.Fatal("Done() = false, want true without a unit split")
	}
	if len(off.units) != 0 {
		t.Fatalf("units = %d, want 0", len(off.units))
	}
	if got, want := plainFrame(off.Frame()), []string{"abcd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("frame = %#v, want %#v", got, want)
	}

	fast := newSequence(rows, DefaultConfig().resolve(), now)
	if fast.Done() {
		t.Fatal("fast mode Done() = true, want the units still hidden")
	}
	if len(fast.units) == 0 {
		t.Fatal("fast mode skipped the unit split")
	}
}

func TestModesProduceDeterministicFrames(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	rows := []render.Row{{Fragments: []render.Fragment{{
		Kind: render.FragmentText,
		Text: "abcd",
	}}}}
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	cfg.ReducedInterval = 2 * time.Millisecond
	cfg.ReducedUnitsPerTick = 3

	off := NewSequence(rows, Config{Mode: display.MotionOff}, now)
	if !off.Done() {
		t.Fatal("off mode should complete immediately")
	}
	if got, want := plainFrame(off.Frame()), []string{"abcd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("off frame = %#v, want %#v", got, want)
	}

	fast := NewSequence(rows, cfg, now)
	fast.Advance(now.Add(time.Millisecond))
	if got, want := plainFrame(fast.Frame()), []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fast frame 1 = %#v, want %#v", got, want)
	}
	fast.Advance(now.Add(2 * time.Millisecond))
	if got, want := plainFrame(fast.Frame()), []string{"ab"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("fast frame 2 = %#v, want %#v", got, want)
	}

	cfg.Mode = display.MotionReduced
	reduced := NewSequence(rows, cfg, now)
	if changed := reduced.Advance(now.Add(time.Millisecond)); changed {
		t.Fatal("reduced mode advanced before its interval")
	}
	reduced.Advance(now.Add(2 * time.Millisecond))
	if got, want := plainFrame(reduced.Frame()), []string{"abc"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("reduced frame = %#v, want %#v", got, want)
	}
}

func TestQueueCompletesOldestRevealOnOverflow(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	cfg := DefaultConfig()
	cfg.MaxQueued = 2
	cfg.FastInterval = time.Second
	queue := NewQueue(cfg, clock)

	if result := queue.Enqueue("one", textRows("one")); !result.Queued || result.QueueSize != 1 {
		t.Fatalf("enqueue one = %#v", result)
	}
	if result := queue.Enqueue("two", textRows("two")); !result.Queued || result.QueueSize != 2 {
		t.Fatalf("enqueue two = %#v", result)
	}
	result := queue.Enqueue("three", textRows("three"))
	if !result.Queued || result.QueueSize != 2 {
		t.Fatalf("enqueue three = %#v, want queued size 2", result)
	}
	if queue.Len() != 2 {
		t.Fatalf("queue len = %d, want 2", queue.Len())
	}
	if queue.OverflowCount() != 1 {
		t.Fatalf("overflow count = %d, want 1", queue.OverflowCount())
	}
	if len(result.Overflow) != 1 {
		t.Fatalf("overflowed reveals = %d, want 1", len(result.Overflow))
	}
	overflowed := result.Overflow[0]
	if overflowed.ID != "one" || overflowed.Reason != CompletionOverflow {
		t.Fatalf("overflow = %#v, want oldest reveal completed by overflow", overflowed)
	}
	if got, want := plainFrame(overflowed.Rows), []string{"one"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("overflow frame = %#v, want %#v", got, want)
	}
	if _, ok := queue.FrameOf("one"); ok {
		t.Fatal("overflowed reveal should not remain queued")
	}
}

func TestQueueBurstOverflowIsDeterministicAndBounded(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	cfg := DefaultConfig()
	cfg.MaxQueued = 3
	cfg.FastInterval = time.Hour
	queue := NewQueue(cfg, clock)

	overflowed := make([]string, 0)
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("message-%02d", i)
		result := queue.Enqueue(id, textRows(id))
		if !result.Queued {
			t.Fatalf("enqueue %s was not queued: %#v", id, result)
		}
		if result.QueueSize > cfg.MaxQueued {
			t.Fatalf("enqueue %s queue size = %d, want <= %d", id, result.QueueSize, cfg.MaxQueued)
		}
		for _, reveal := range result.Overflow {
			overflowed = append(overflowed, reveal.ID)
			if reveal.Reason != CompletionOverflow {
				t.Fatalf("overflow reason for %s = %q, want %q", reveal.ID, reveal.Reason, CompletionOverflow)
			}
			if got, want := plainFrame(reveal.Rows), []string{reveal.ID}; !reflect.DeepEqual(got, want) {
				t.Fatalf("overflow rows for %s = %#v, want %#v", reveal.ID, got, want)
			}
		}
	}

	wantOverflowed := []string{
		"message-00",
		"message-01",
		"message-02",
		"message-03",
		"message-04",
		"message-05",
		"message-06",
	}
	if !reflect.DeepEqual(overflowed, wantOverflowed) {
		t.Fatalf("overflowed IDs = %#v, want %#v", overflowed, wantOverflowed)
	}
	if got, want := queue.Len(), cfg.MaxQueued; got != want {
		t.Fatalf("queue len = %d, want %d", got, want)
	}
	if got, want := queue.OverflowCount(), len(wantOverflowed); got != want {
		t.Fatalf("overflow count = %d, want %d", got, want)
	}
	for _, id := range []string{"message-07", "message-08", "message-09"} {
		if _, ok := queue.FrameOf(id); !ok {
			t.Fatalf("active frames missing %s", id)
		}
	}
}

func TestQueueUsesFakeClockForCompletion(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	queue := NewQueue(cfg, clock)
	queue.Enqueue("message", textRows("ab"))

	if result := queue.Advance(); result.Changed {
		t.Fatalf("advance without time changed frame: %#v", result)
	}
	clock.Add(time.Millisecond)
	if result := queue.Advance(); !result.Changed || len(result.Completed) != 0 {
		t.Fatalf("first advance = %#v, want changed incomplete", result)
	}
	clock.Add(time.Millisecond)
	result := queue.Advance()
	if !result.Changed || len(result.Completed) != 1 || result.Completed[0].Reason != CompletionFinished {
		t.Fatalf("second advance = %#v, want completed reveal", result)
	}
	if got, want := plainFrame(result.Completed[0].Rows), []string{"ab"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("completed frame = %#v, want %#v", got, want)
	}
}

func TestFrameIsReusedUntilProgressChanges(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	sequence := NewSequence(benchRows(200), cfg, now)
	sequence.Advance(now.Add(50 * time.Millisecond))
	sequence.Frame()

	if allocs := testing.AllocsPerRun(10, func() { sequence.Frame() }); allocs != 0 {
		t.Fatalf("repeated Frame allocated %.0f times, want the cached frame reused", allocs)
	}
	before := plainFrame(sequence.Frame())
	sequence.Advance(now.Add(51 * time.Millisecond))
	if after := plainFrame(sequence.Frame()); reflect.DeepEqual(after, before) {
		t.Fatalf("frame after advancing = %#v, want one more unit visible", after)
	}
}

func TestQueueFrameOfFindsQueuedReveals(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	queue := NewQueue(cfg, clock)
	queue.Enqueue("message", textRows("abc"))
	clock.Add(2 * time.Millisecond)
	queue.Advance()

	frame, ok := queue.FrameOf("message")
	if !ok {
		t.Fatal("FrameOf(message) found nothing, want the queued reveal")
	}
	if got, want := plainFrame(frame), []string{"ab"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("FrameOf(message) = %#v, want %#v", got, want)
	}
	if frame, ok := queue.FrameOf("missing"); ok || frame != nil {
		t.Fatalf("FrameOf(missing) = %#v, %v; want nil, false", frame, ok)
	}
}

func TestQueueTickIntervalFollowsMotionMode(t *testing.T) {
	cfg := DefaultConfig()
	if got, want := NewQueue(cfg, nil).TickInterval(), cfg.FastInterval; got != want {
		t.Fatalf("fast tick interval = %v, want %v", got, want)
	}
	cfg.Mode = display.MotionReduced
	if got, want := NewQueue(cfg, nil).TickInterval(), cfg.ReducedInterval; got != want {
		t.Fatalf("reduced tick interval = %v, want %v", got, want)
	}
}

// TestQueueAdvanceReleasesCompletedReveals checks that finished reveals do
// not stay reachable from the spare capacity of the queue's slice (UI-025).
func TestQueueAdvanceReleasesCompletedReveals(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	queue := NewQueue(cfg, clock)
	queue.Enqueue("short", textRows("a"))
	queue.Enqueue("long", textRows("abcdef"))
	clock.Add(time.Millisecond)

	if result := queue.Advance(); len(result.Completed) != 1 {
		t.Fatalf("completed = %#v, want the short reveal", result.Completed)
	}
	for i, item := range queue.items[len(queue.items):cap(queue.items)] {
		if item.id != "" || item.sequence.rows != nil {
			t.Fatalf("spare slot %d still holds reveal %q", i, item.id)
		}
	}
}

func textRows(text string) []render.Row {
	return []render.Row{{Fragments: []render.Fragment{{
		Kind: render.FragmentText,
		Text: text,
	}}}}
}

func plainFrame(rows []render.Row) []string {
	plain := make([]string, 0, len(rows))
	for _, row := range rows {
		plain = append(plain, row.Plain())
	}
	return plain
}

// unitFragments lists the fragment text each reveal unit adds: one grapheme
// cluster of splittable text, or a whole atomic fragment.
func unitFragments(rows []render.Row) []render.Fragment {
	var out []render.Fragment
	previous := revealUnit{row: -1}
	for _, unit := range splitUnits(rows) {
		start := 0
		if unit.row == previous.row && unit.frag == previous.frag {
			start = previous.end
		}
		fragment := rows[unit.row].Fragments[unit.frag]
		fragment.Text = fragment.Text[start:unit.end]
		out = append(out, fragment)
		previous = unit
	}
	return out
}

func emojiRevealUnits(units []render.Fragment) []render.Fragment {
	var out []render.Fragment
	for _, unit := range units {
		if unit.Kind == render.FragmentEmojiFallback {
			out = append(out, unit)
		}
	}
	return out
}

// TestFrameMatchesPerUnitRebuild pins Frame to the original algorithm, which
// appended every visible grapheme unit to fresh rows one at a time (UI-006).
// The rows mix plain and colored text, atomic and styled fragments, a reserved
// width on splittable text, mergeable neighbors, empty fragments, an empty
// row, and a rendered chat message with chrome.
func TestFrameMatchesPerUnitRebuild(t *testing.T) {
	now := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.FastInterval = time.Millisecond
	mixed := []render.Row{
		{Fragments: []render.Fragment{
			{Kind: render.FragmentTimestamp, Text: "20:00"},
			{Kind: render.FragmentText, Text: " hi "},
			{Kind: render.FragmentText, Text: "there"},
			{Kind: render.FragmentMention, Text: "@viewer"},
			{Kind: render.FragmentText, Text: ""},
			{Kind: render.FragmentText, Text: "é👨‍👩‍👧 ok", Style: render.FragmentStyle{Foreground: "#ff0000"}},
		}},
		{},
		{Fragments: []render.Fragment{
			{Kind: render.FragmentText, Text: "wide", WidthCells: 9},
			{Kind: render.FragmentText, Text: "tail"},
			{Kind: render.FragmentText, Text: "VIP", Style: render.FragmentStyle{Bold: true}},
			{Kind: render.FragmentText, Text: "end"},
		}},
	}
	cases := map[string][]render.Row{"mixed": mixed, "chat": benchRows(120)}
	for name, rows := range cases {
		// Every visible count, which covers the pinned 0, 1, 7, half and all.
		total := len(referenceUnits(rows))
		for visible := 0; visible <= total; visible++ {
			sequence := NewSequence(rows, cfg, now)
			if visible > 0 {
				sequence.Advance(now.Add(time.Duration(visible) * time.Millisecond))
			}
			if got, want := sequence.Frame(), referenceFrame(rows, visible); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s frame at %d of %d units =\n%#v\nwant\n%#v", name, visible, total, got, want)
			}
		}
	}
}

type referenceUnit struct {
	row      int
	fragment render.Fragment
}

// referenceUnits is the original unit split: one fragment per grapheme
// cluster of splittable text, with its reserved width dropped, and one per
// atomic fragment.
func referenceUnits(rows []render.Row) []referenceUnit {
	var units []referenceUnit
	for rowIndex, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Text == "" {
				continue
			}
			if isAtomic(fragment) {
				units = append(units, referenceUnit{rowIndex, fragment})
				continue
			}
			graphemes := uniseg.NewGraphemes(fragment.Text)
			for graphemes.Next() {
				next := fragment
				next.Text = graphemes.Str()
				next.WidthCells = 0
				units = append(units, referenceUnit{rowIndex, next})
			}
		}
	}
	return units
}

// referenceFrame is the original Frame: every visible unit appended to fresh
// rows, and a clone of the rows once every unit is visible.
func referenceFrame(rows []render.Row, visible int) []render.Row {
	units := referenceUnits(rows)
	if visible >= len(units) {
		return cloneRows(rows)
	}
	frame := make([]render.Row, len(rows))
	for _, unit := range units[:visible] {
		frame[unit.row].Append(unit.fragment)
	}
	return frame
}

func TestSequenceAdvanceBoundaryOverflowSafety(t *testing.T) {
	rows := textRows("hello world")
	now2026 := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)

	t.Run("zero time start to zero now does not advance or panic", func(t *testing.T) {
		seq := NewSequence(rows, DefaultConfig(), time.Time{})
		if seq.Advance(time.Time{}) {
			t.Fatal("Advance(zero) = true, want false")
		}
		_ = seq.Frame()
	})

	t.Run("zero time start to current wall time completes without overflow", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.FastInterval = time.Nanosecond
		cfg.FastUnitsPerTick = 1_000_000
		seq := NewSequence(rows, cfg, time.Time{})
		if !seq.Advance(now2026) {
			t.Fatal("Advance(now2026) = false, want true")
		}
		if !seq.Done() {
			t.Fatal("Done() = false, want true")
		}
		if got, want := plainFrame(seq.Frame()), []string{"hello world"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Frame() = %#v, want %#v", got, want)
		}
	})

	t.Run("huge elapsed jump and huge unitsPerTick never overflow", func(t *testing.T) {
		cfg := DefaultConfig()
		cfg.FastInterval = time.Nanosecond
		cfg.FastUnitsPerTick = math.MaxInt
		seq := NewSequence(rows, cfg, now2026)
		if !seq.Advance(now2026.AddDate(500, 0, 0)) {
			t.Fatal("Advance(500y) = false, want true")
		}
		if !seq.Done() {
			t.Fatal("Done() = false, want true")
		}
		if got, want := plainFrame(seq.Frame()), []string{"hello world"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Frame() = %#v, want %#v", got, want)
		}
	})

	t.Run("backward clock jump and max interval return false safely", func(t *testing.T) {
		seq := NewSequence(rows, DefaultConfig(), now2026)
		if seq.Advance(time.Time{}) {
			t.Fatal("Advance(earlier zero time) = true, want false")
		}
		_ = seq.Frame()

		cfg := DefaultConfig()
		cfg.FastInterval = time.Duration(math.MaxInt64)
		maxSeq := NewSequence(rows, cfg, now2026)
		if maxSeq.Advance(now2026.Add(time.Second)) {
			t.Fatal("Advance with MaxInt64 interval = true, want false")
		}
		_ = maxSeq.Frame()
	})
}
