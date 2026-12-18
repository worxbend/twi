package app

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// These budget tests pin the scaling contracts of the phase 7 performance
// work (PERF-025) and the allocation work since. They count bytes,
// allocations and renders, not wall time, so they are deterministic and run
// in plain `go test ./...` as part of the blocking gate.

// TestIngestAllocsIndependentOfBacklog pins PERF-003: a message arriving while
// the reader is scrolled up must not rebuild the whole backlog.
//
// It compares allocated bytes, not allocation counts: the per-message backlog
// rebuild is a few large slices, so the count barely moves with backlog size
// (about 42k vs 47k at T-010) while the bytes triple.
func TestIngestAllocsIndependentOfBacklog(t *testing.T) {
	small := scrolledIngestBytes(t, 200)
	large := scrolledIngestBytes(t, 2000)
	if ratio := large / small; ratio >= 1.5 {
		t.Fatalf("Update+View allocated bytes grow with backlog: %.0f B/op at 200, %.0f B/op at 2000 (ratio %.2f, want < 1.5)", small, large, ratio)
	}
}

// scrolledIngestBytes reports bytes allocated by one arriving message plus one
// View, with the active channel scrolled away from the bottom.
func scrolledIngestBytes(t *testing.T, backlog int) float64 {
	t.Helper()
	h, clock := newWorkloadHarness(t, tuiWorkload{name: "scrolled", channels: 1, backlog: backlog, animation: "off"})
	channel := harnessActiveChannel(h)
	harnessSetScroll(h, 5)
	next := backlog
	ingest := func() {
		h.send(chatClientMessageMsg{message: workloadMessage(channel, next, clock.now), ok: true})
		next++
		_ = harnessDraw(h)
	}
	return bytesPerRun(20, ingest)
}

// TestMinuteBoundaryDoesNotRerenderOldMessages pins PERF-006: crossing a
// minute must re-render only rows whose displayed time text changed. Every
// author is in the roster, as in a live channel, so each one's "seen" age
// changes every minute. Inline rows do not draw it and must stay cached.
// Grouped headers draw it and must re-render.
func TestMinuteBoundaryDoesNotRerenderOldMessages(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		h, clock := newWorkloadHarness(t, tuiWorkload{name: "minute", channels: 1, animation: "off"})
		oldIDs, recentID := seedMinuteBoundary(h, clock.now)
		before, afterBoundary, afterRepeat := crossMinute(h, clock)
		if stale := rerendered(oldIDs, before, afterBoundary); stale != 0 {
			t.Fatalf("minute boundary re-rendered %d of %d messages older than five minutes, want 0", stale, len(oldIDs))
		}
		if afterBoundary[recentID] == before[recentID] {
			t.Fatal("two-minute-old message kept its stale relative timestamp across the minute boundary")
		}
		if afterRepeat[recentID] != afterBoundary[recentID] {
			t.Fatal("two-minute-old message re-rendered again within the same minute, want exactly one miss")
		}
	})
	t.Run("grouped", func(t *testing.T) {
		h, clock := newWorkloadHarness(t, tuiWorkload{name: "minute", channels: 1, animation: "off"})
		h.press(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
		oldIDs, _ := seedMinuteBoundary(h, clock.now)
		before, afterBoundary, afterRepeat := crossMinute(h, clock)
		if !strings.Contains(harnessChatText(h), "seen 4") {
			t.Fatalf("grouped headers draw no minute-scale seen age at 120 columns:\n%s", harnessChatText(h))
		}
		if rerendered(oldIDs, before, afterBoundary) == 0 {
			t.Fatal("minute boundary kept every grouped header's stale seen age, want those headers re-rendered")
		}
		if stale := rerendered(oldIDs, afterBoundary, afterRepeat); stale != 0 {
			t.Fatalf("%d grouped headers re-rendered again within the same minute, want 0", stale)
		}
	})
}

// TestMinuteBoundaryRendersOnlyVisibleGroupedHeaders pins the grouped half
// of the shortcut. Every author's "seen" age moves from 41-45m to 42-46m:
// new text, same widths. The visible headers are drawn again for their new
// text (render.Retime); the hundreds above them keep their cached rows and
// row counts.
func TestMinuteBoundaryRendersOnlyVisibleGroupedHeaders(t *testing.T) {
	h, clock := newWorkloadHarness(t, tuiWorkload{name: "minute", channels: 1, animation: "off"})
	h.press(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	oldIDs, _ := seedMinuteBoundary(h, clock.now)
	before, afterBoundary, _ := crossMinute(h, clock)
	visible := harnessLayout(h).chat.contentHeight
	if got := rerendered(oldIDs, before, afterBoundary); got == 0 || got > visible {
		t.Fatalf("minute boundary re-rendered %d of %d grouped headers, want between 1 and the %d visible rows", got, len(oldIDs), visible)
	}
	assertViewportMatchesReference(t, h, 0)
}

// TestMinuteBoundaryWarmFrameMatchesCold holds the minute-boundary shortcuts
// to a full redraw. After the clock moves a minute, an hour or forty days,
// the frame drawn from the warm row cache, its grouped headers retimed in
// place (render.Retime) and painted again, is the frame an empty cache
// draws: inline and grouped, at the tail and scrolled back.
func TestMinuteBoundaryWarmFrameMatchesCold(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		h, clock := newMinuteBoundaryHarness(t, grouped)
		for _, step := range []time.Duration{minuteBoundaryStep, time.Hour, 40 * 24 * time.Hour} {
			for _, offset := range []int{0, 300} {
				harnessSetScroll(h, offset)
				_ = harnessDraw(h)
				clock.now = clock.now.Add(step)
				h.send(frameMsg{At: clock.now})
				harnessSetScroll(h, offset)
				if warm, cold := harnessDraw(h).Content, harnessColdDraw(h); warm != cold {
					t.Fatalf("grouped %t, %s later, scrolled %d rows: the warm frame differs from a cold one", grouped, step, offset)
				}
			}
		}
	}
}

// seedMinuteBoundary seeds 500 messages 12 to 45 minutes old and one two
// minutes old, and puts every author in the roster. The authors were first
// seen 41 to 45 minutes ago, so each "seen" age changes at a minute boundary.
func seedMinuteBoundary(h *shellHarness, now time.Time) (oldIDs []string, recentID string) {
	const oldCount = 500
	channel := harnessActiveChannel(h)
	messages := make([]twitch.ChatMessage, 0, oldCount+1)
	for index := range oldCount {
		messages = append(messages, workloadMessage(channel, index, now.Add(-45*time.Minute+time.Duration(index)*4*time.Second)))
		oldIDs = append(oldIDs, messages[index].ID)
	}
	messages = append(messages, workloadMessage(channel, oldCount, now.Add(-2*time.Minute)))
	harnessSeedSettled(h, messages)
	for _, message := range messages {
		harnessActiveRoster(h).ObserveMessage(message)
	}
	return oldIDs, messages[oldCount].ID
}

// crossMinute draws a frame, one 61 seconds later, and one more in that
// minute, and returns the row cache after each.
func crossMinute(h *shellHarness, clock *appFakeClock) (before, afterBoundary, afterRepeat map[string]*render.Row) {
	advanceFrame(h, clock, 0)
	before = rowCacheSnapshot(h)
	advanceFrame(h, clock, 61*time.Second)
	afterBoundary = rowCacheSnapshot(h)
	advanceFrame(h, clock, 0)
	return before, afterBoundary, rowCacheSnapshot(h)
}

// rerendered counts the ids whose cached rows changed between two snapshots.
func rerendered(ids []string, before, after map[string]*render.Row) int {
	count := 0
	for _, id := range ids {
		if after[id] != before[id] {
			count++
		}
	}
	return count
}

// TestRowCacheHitDoesNotAllocate pins the row cache key: a hit compares the
// clock-dependent text a row draws without building it, in either layout.
func TestRowCacheHitDoesNotAllocate(t *testing.T) {
	now := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	message := workloadMessage("channel0", 0, now.Add(-time.Hour))
	for _, layout := range []display.LayoutMode{display.LayoutInline, display.LayoutGrouped} {
		opts := render.DefaultOptions(120)
		opts.Layout = layout
		opts.Meta = render.AuthorMeta{
			Role: "mod", SubscribedMonths: 3, FollowKnown: true, FollowsSince: now.Add(-90 * 24 * time.Hour),
			FirstSeen: now.Add(-40 * time.Minute), Now: now,
		}
		cache := newChatRowCache()
		cache.seed(message, opts, render.Rows(message, opts))
		if _, ok := cache.lookup(message, opts); !ok {
			t.Fatalf("%s: lookup missed the rows just seeded", layout)
		}
		if allocs := testing.AllocsPerRun(100, func() { _, _ = cache.lookup(message, opts) }); allocs != 0 {
			t.Errorf("%s: a row cache hit allocates %.0f times, want 0", layout, allocs)
		}
	}
}

// newWorkloadHarness wraps a workload model so budget tests and benchmarks
// drive it through shellHarness.
func newWorkloadHarness(t testing.TB, workload tuiWorkload) (*shellHarness, *appFakeClock) {
	t.Helper()
	model, clock := newWorkloadModel(workload)
	return newHarness(t, model), clock
}

// advanceFrame moves the shared clock and delivers one frame tick and View.
func advanceFrame(h *shellHarness, clock *appFakeClock, step time.Duration) {
	h.t.Helper()
	clock.now = clock.now.Add(step)
	h.send(frameMsg{At: clock.now})
	_ = harnessDraw(h)
}

// rowCacheSnapshot records the identity of each cached row slice; an entry
// whose first row moved was re-rendered (a cache miss).
func rowCacheSnapshot(h *shellHarness) map[string]*render.Row {
	cache := h.channel(harnessActiveChannel(h)).timeline.rowCache
	identities := make(map[string]*render.Row, len(cache.entries))
	for id, entry := range cache.entries {
		if len(entry.rows) > 0 {
			identities[id] = &entry.rows[0]
		}
	}
	return identities
}

// TestAnimationOffRendersOnce pins PERF-007: with motion off, a message is
// rendered once, not once for a discarded reveal and again for the backlog.
func TestAnimationOffRendersOnce(t *testing.T) {
	renders := installRowRenderCounter(t)
	h, clock := newWorkloadHarness(t, tuiWorkload{name: "off", channels: 1, animation: "off"})
	const arrivals = 10
	for index := range arrivals {
		h.send(chatClientMessageMsg{message: workloadMessage(harnessActiveChannel(h), index, clock.now), ok: true})
		_ = harnessDraw(h)
	}
	_ = harnessDraw(h)
	if *renders != arrivals {
		t.Fatalf("render.Rows ran %d times for %d messages with animation off, want one each", *renders, arrivals)
	}
}

// installRowRenderCounter counts render.Rows calls made by the shell and
// restores the real renderer when the test ends.
func installRowRenderCounter(t *testing.T) *int {
	t.Helper()
	var renders int
	previous := renderRows
	renderRows = func(message twitch.ChatMessage, opts render.Options) []render.Row {
		renders++
		return previous(message, opts)
	}
	t.Cleanup(func() { renderRows = previous })
	return &renders
}

// viewAllocBudgets are the warm 120x40 View allocation ceilings, at most
// +25% over the counts measured on 2026-12-18 with go1.27.4 linux/amd64:
// busy-one 815, busy-many 949 and quiet-many 973 allocations per View, the
// same under -race. The counts repeat exactly from run to run, so the whole
// quarter is regression margin: 201 more allocations fail busy-one. The
// busy-one baseline was 41,248 at T-010, 1,088 before iteration 4 and 880
// before the TUI overhaul; docs/tui-performance.md records them. Busy-many
// and quiet-many were 1,397 and 2,217 until the sidebar drew its rows from
// inks formatted once per theme.
var viewAllocBudgets = []struct {
	workload string
	budget   int
}{
	{"busy-one", 1_015},
	{"busy-many", 1_185},
	{"quiet-many", 1_215},
}

// TestViewAllocBudget pins PERF-012: a warm frame of one busy channel, ten
// busy channels or 100 quiet channels stays within a fixed allocation budget.
func TestViewAllocBudget(t *testing.T) {
	for _, tc := range viewAllocBudgets {
		t.Run(tc.workload, func(t *testing.T) {
			model, _ := newWorkloadModel(workloadNamed(t, tc.workload))
			warmRenderCaches(model)
			allocs := testing.AllocsPerRun(10, func() { _ = model.View() })
			if allocs > float64(tc.budget) {
				t.Fatalf("warm %s View allocates %.0f times, budget %d", tc.workload, allocs, tc.budget)
			}
		})
	}
}

func workloadNamed(t testing.TB, name string) tuiWorkload {
	t.Helper()
	for _, workload := range tuiWorkloads {
		if workload.name == name {
			return workload
		}
	}
	t.Fatalf("no TUI workload named %q", name)
	return tuiWorkload{}
}

// TestTrimScrollbackLeavesAppendHeadroom pins the capacity trimScrollback
// leaves behind: the fresh arrays hold every append up to the next trim, so
// a busy channel does not copy its whole backlog again on the first message
// after a trim.
func TestTrimScrollbackLeavesAppendHeadroom(t *testing.T) {
	const limit = 1000
	margin := scrollbackTrimMargin(limit)
	timeline := chatTimeline{scrollback: limit, rowCache: newChatRowCache()}
	messages := make([]twitch.ChatMessage, limit+margin+1)
	for index := range messages {
		messages[index] = twitch.ChatMessage{ID: fmt.Sprintf("m-%d", index), AuthorLogin: "viewer", Text: "hello"}
	}
	for _, message := range messages {
		timeline.AppendSettled(message)
	}
	if len(timeline.messages) != limit || len(timeline.traits) != limit {
		t.Fatalf("after the first trim: %d messages, %d traits, want %d of each", len(timeline.messages), len(timeline.traits), limit)
	}
	if cap(timeline.messages) < limit+margin+1 || cap(timeline.traits) < limit+margin+1 {
		t.Fatalf("after a trim: cap(messages) = %d, cap(traits) = %d, want at least %d", cap(timeline.messages), cap(timeline.traits), limit+margin+1)
	}

	// AllocsPerRun makes one warm-up call, so margin calls in all fill the
	// buffer to limit+margin, the most it holds before the next trim.
	next := 0
	allocs := testing.AllocsPerRun(margin-1, func() {
		timeline.AppendSettled(messages[next])
		next++
	})
	if allocs != 0 {
		t.Fatalf("AppendSettled up to the next trim allocates %.2f times per message, want 0", allocs)
	}
	if got := len(timeline.messages); got != limit+margin {
		t.Fatalf("buffer before the next trim holds %d messages, want %d", got, limit+margin)
	}
	timeline.AppendSettled(messages[next])
	if len(timeline.messages) != limit || cap(timeline.messages) < limit+margin+1 {
		t.Fatalf("after the next trim: len %d, cap %d, want len %d and cap at least %d", len(timeline.messages), cap(timeline.messages), limit, limit+margin+1)
	}
}

// updateFrameAllocs and updateFrameBytes are one warm busy-one
// Update(frameMsg), measured on 2026-12-18 with go1.27.4 on linux/amd64; the
// -race build measures the same. Most of the bytes are the two heap copies of shellModel
// that every Update makes (the value receiver and the tea.Model it returns),
// which is why the theme is shared by pointer: held by value it added 1,488
// bytes to each copy, 8,216 B per frame in all.
// TestUpdateFrameAllocationPin fails when either grows by more than a quarter.
const (
	updateFrameAllocs = 3
	updateFrameBytes  = 4632
)

func TestUpdateFrameAllocationPin(t *testing.T) {
	h, clock := newWorkloadHarness(t, workloadNamed(t, "busy-one"))
	_ = harnessDraw(h)
	frame := func() {
		clock.now = clock.now.Add(defaultFrameInterval)
		h.send(frameMsg{At: clock.now})
	}
	for range 20 {
		frame()
	}
	const runs = 100
	allocs := testing.AllocsPerRun(runs, frame)
	bytes := bytesPerRun(runs, frame)
	t.Logf("warm busy-one Update(frameMsg): %.0f allocs, %.0f B", allocs, bytes)
	if allocs > updateFrameAllocs*1.25 {
		t.Errorf("warm busy-one Update(frameMsg) allocates %.0f times, pinned at %d (+25%%)", allocs, updateFrameAllocs)
	}
	if bytes > updateFrameBytes*1.25 {
		t.Errorf("warm busy-one Update(frameMsg) allocates %.0f B, pinned at %d (+25%%)", bytes, updateFrameBytes)
	}
}

// groupedBoundaryAllocs is one warm grouped busy-one frame whose clock crosses
// a minute, every author in the roster: the grouped-boundary case of
// BenchmarkMinuteBoundaryFrame, measured on 2026-12-18 with go1.27.4 on
// linux/amd64, the same under -race. It was 5,616, about 5.8 times the
// grouped steady frame, while every header whose "seen" age changed was
// rendered again; now a header keeps its row count by arithmetic
// (render.KeepsRowCount) and redraws only its clock (render.Retime).
// TestGroupedMinuteBoundaryAllocationPin fails when the frame grows by more
// than a quarter, or past the 2x boundary SLO of docs/tui-performance.md.
const groupedBoundaryAllocs = 1_034

func TestGroupedMinuteBoundaryAllocationPin(t *testing.T) {
	paint, base := newMinuteBoundaryFixture(t, true)
	rewind := func() { paint(base) }
	allocs := allocsPerRunBetween(10, func() { paint(base.Add(minuteBoundaryStep)) }, rewind)
	steady := allocsPerRunBetween(10, func() { paint(base.Add(defaultFrameInterval)) }, rewind)
	t.Logf("warm grouped busy-one frame: %.0f allocs across a minute boundary, %.0f steady", allocs, steady)
	if allocs > groupedBoundaryAllocs*1.25 {
		t.Errorf("warm grouped busy-one minute-boundary frame allocates %.0f times, pinned at %d (+25%%)", allocs, groupedBoundaryAllocs)
	}
	if allocs > 2*steady {
		t.Errorf("warm grouped busy-one minute-boundary frame allocates %.0f times, over twice the steady frame's %.0f", allocs, steady)
	}
}

// allocsPerRunBetween is testing.AllocsPerRun for a call that must be undone
// before it can run again: the heap allocations of f, averaged over runs
// after one warm-up call, with between run off the count after each call.
func allocsPerRunBetween(runs int, f, between func()) float64 {
	// One P keeps other goroutines from adding to Mallocs, as AllocsPerRun does.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	f()
	between()
	var before, after runtime.MemStats
	var mallocs uint64
	for range runs {
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		mallocs += after.Mallocs - before.Mallocs
		between()
	}
	return float64(mallocs) / float64(runs)
}

// bytesPerRun is testing.AllocsPerRun for bytes: the heap bytes f allocates
// per call, averaged over runs after one warm-up call.
func bytesPerRun(runs int, f func()) float64 {
	// One P keeps other goroutines from adding to TotalAlloc, as AllocsPerRun does.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	f()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		f()
	}
	runtime.ReadMemStats(&after)
	return float64(after.TotalAlloc-before.TotalAlloc) / float64(runs)
}
