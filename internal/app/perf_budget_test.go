package app

import (
	"runtime"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/render"
)

// These budget tests pin the scaling contracts of the phase 7 performance
// work (PERF-025). Each stays skipped until the task named in its Skip call
// lands the fix and deletes that line. They count allocations and renders,
// not wall time, so they are deterministic and safe in plain `go test ./...`.

// TestIngestAllocsIndependentOfBacklog pins PERF-003: a message arriving while
// the reader is scrolled up must not rebuild the whole backlog.
//
// It compares allocated bytes, not allocation counts: the per-message backlog
// rebuild is a few large slices, so the count barely moves with backlog size
// (about 42k vs 47k at T-010) while the bytes triple.
func TestIngestAllocsIndependentOfBacklog(t *testing.T) {
	t.Skip("enabled by T-154")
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
	channel := h.m.activeChannelName()
	h.channel(channel).scrollOffset = 5
	next := backlog
	ingest := func() {
		h.send(chatClientMessageMsg{message: workloadMessage(channel, next, clock.now), ok: true})
		next++
		_ = h.m.View()
	}
	ingest()
	const runs = 20
	// One P keeps other goroutines from adding to TotalAlloc, as AllocsPerRun does.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range runs {
		ingest()
	}
	runtime.ReadMemStats(&after)
	return float64(after.TotalAlloc-before.TotalAlloc) / runs
}

// TestMinuteBoundaryDoesNotRerenderOldMessages pins PERF-006: crossing a
// minute must re-render only rows whose displayed time text changed.
func TestMinuteBoundaryDoesNotRerenderOldMessages(t *testing.T) {
	t.Skip("enabled by T-153")
	const oldCount = 500
	h, clock := newWorkloadHarness(t, tuiWorkload{name: "minute", channels: 1, animation: "off"})
	state := h.channel(h.m.activeChannelName())
	oldIDs := make([]string, 0, oldCount)
	for index := range oldCount {
		message := workloadMessage(state.name, index, clock.now.Add(-2*time.Hour+time.Duration(index)*time.Second))
		state.messages = append(state.messages, message)
		oldIDs = append(oldIDs, message.ID)
	}
	recent := workloadMessage(state.name, oldCount, clock.now.Add(-2*time.Minute))
	state.messages = append(state.messages, recent)
	advanceFrame(h, clock, 0)
	before := rowCacheSnapshot(h.m)

	advanceFrame(h, clock, 61*time.Second)
	afterBoundary := rowCacheSnapshot(h.m)
	advanceFrame(h, clock, 0)
	afterRepeat := rowCacheSnapshot(h.m)

	stale := 0
	for _, id := range oldIDs {
		if afterBoundary[id] != before[id] {
			stale++
		}
	}
	if stale != 0 {
		t.Fatalf("minute boundary re-rendered %d of %d messages older than an hour, want 0", stale, oldCount)
	}
	if afterBoundary[recent.ID] == before[recent.ID] {
		t.Fatal("two-minute-old message kept its stale relative timestamp across the minute boundary")
	}
	if afterRepeat[recent.ID] != afterBoundary[recent.ID] {
		t.Fatal("two-minute-old message re-rendered again within the same minute, want exactly one miss")
	}
}

// newWorkloadHarness wraps a workload model so budget tests drive it
// through shellHarness.
func newWorkloadHarness(t *testing.T, workload tuiWorkload) (*shellHarness, *appFakeClock) {
	t.Helper()
	model, clock := newWorkloadModel(workload)
	return &shellHarness{t: t, m: model}, clock
}

// advanceFrame moves the shared clock and delivers one frame tick and View.
func advanceFrame(h *shellHarness, clock *appFakeClock, step time.Duration) {
	h.t.Helper()
	clock.now = clock.now.Add(step)
	h.send(animation.FrameMsg{At: clock.now})
	_ = h.m.View()
}

// rowCacheSnapshot records the identity of each cached row slice; an entry
// whose first row moved was re-rendered (a cache miss).
func rowCacheSnapshot(model shellModel) map[string]*render.Row {
	identities := make(map[string]*render.Row, len(model.rowCache.entries))
	for id, entry := range model.rowCache.entries {
		if len(entry.rows) > 0 {
			identities[id] = &entry.rows[0]
		}
	}
	return identities
}

// TestAnimationOffRendersOnce pins PERF-007: with motion off, a message is
// rendered once, not once for a discarded reveal and again for the backlog.
func TestAnimationOffRendersOnce(t *testing.T) {
	t.Skip("enabled by T-156")
	renders := installRowRenderCounter(t)
	h, clock := newWorkloadHarness(t, tuiWorkload{name: "off", channels: 1, animation: "off"})
	const arrivals = 10
	for index := range arrivals {
		h.send(chatClientMessageMsg{message: workloadMessage(h.m.activeChannelName(), index, clock.now), ok: true})
		_ = h.m.View()
	}
	_ = h.m.View()
	if *renders != arrivals {
		t.Fatalf("render.Rows ran %d times for %d messages with animation off, want one each", *renders, arrivals)
	}
}

// installRowRenderCounter counts render.Rows calls made by the shell. It needs
// the `var renderRows = render.Rows` seam that T-156 adds; until then it fails
// loudly so an enabled stub can never pass without counting anything.
func installRowRenderCounter(t *testing.T) *int {
	t.Helper()
	t.Fatal("renderRows seam missing: T-156 adds `var renderRows = render.Rows`, routes shell rendering through it and wraps it here with a counter restored by t.Cleanup")
	return nil
}

// viewAllocBudget is the warm 120x40 busy-one View allocation ceiling. T-158
// sets it to its post-fix baseline times two; the pre-fix warm baseline at
// T-010 is recorded in docs/tui-performance.md.
const viewAllocBudget = 0

// TestViewAllocBudget pins PERF-012: a warm frame of a busy channel stays
// within a fixed allocation budget.
func TestViewAllocBudget(t *testing.T) {
	t.Skip("enabled by T-158")
	model, _ := newWorkloadModel(workloadNamed(t, "busy-one"))
	warmRenderCaches(model)
	allocs := testing.AllocsPerRun(10, func() { _ = model.View() })
	if allocs > viewAllocBudget {
		t.Fatalf("warm busy-one View allocates %.0f times, budget %d", allocs, viewAllocBudget)
	}
}

func workloadNamed(t *testing.T, name string) tuiWorkload {
	t.Helper()
	for _, workload := range tuiWorkloads {
		if workload.name == name {
			return workload
		}
	}
	t.Fatalf("no TUI workload named %q", name)
	return tuiWorkload{}
}
