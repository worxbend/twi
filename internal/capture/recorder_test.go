package capture

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

func openFake(t *testing.T, store *fakeStore, channels ...string) *Recorder {
	t.Helper()
	r, err := Open(t.Context(), store, mustChannels(t, channels...), automation.TransportIRC, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mustChannels(t *testing.T, names ...string) []twitch.Channel {
	t.Helper()
	channels, err := twitch.ParseChannels(names)
	if err != nil {
		t.Fatalf("channels %q: %v", names, err)
	}
	return channels
}

var scriptAt = time.Now().UTC()

// recorderScripts pin which store calls each event script makes.
var recorderScripts = []struct {
	name   string
	script func(r *Recorder)
	want   []string
}{
	{
		name:   "ready on an unselected channel opens no coverage",
		script: func(r *Recorder) { r.Offer(readyEvent("beta", scriptAt)) },
		want:   []string{"end:clean=true"},
	},
	{
		name: "ready is idempotent and room state counts as ready",
		script: func(r *Recorder) {
			r.Offer(roomStateEvent("Alpha", scriptAt))
			r.Offer(readyEvent("alpha", scriptAt))
		},
		want: []string{"begin:alpha", "end:clean=true"},
	},
	{
		name: "records of unselected or parted channels are not stored",
		script: func(r *Recorder) {
			r.Offer(readyEvent("alpha", scriptAt))
			r.Offer(messageEvent("beta", "b1", scriptAt))
			r.PartChannel("alpha", scriptAt)
			r.Offer(messageEvent("alpha", "a1", scriptAt))
			r.Offer(readyEvent("alpha", scriptAt))
		},
		want: []string{"begin:alpha", "end_channel:alpha", "end:clean=true"},
	},
	{
		name: "a joined channel is captured again from its next ready",
		script: func(r *Recorder) {
			r.PartChannel("alpha", scriptAt)
			r.JoinChannel("alpha")
			r.Offer(roomStateEvent("alpha", scriptAt))
			r.Offer(messageEvent("alpha", "a1", scriptAt))
		},
		want: []string{"begin:alpha", "append:1", "end:clean=true"},
	},
	{
		name: "a disconnect writes a reason gap per ready channel, then ends coverage",
		script: func(r *Recorder) {
			r.Offer(readyEvent("alpha", scriptAt))
			r.Offer(disconnectEvent(scriptAt))
			r.Offer(disconnectEvent(scriptAt))
		},
		want: []string{"begin:alpha", "gap:alpha:disconnected", "end:clean=false", "end:clean=false", "end:clean=true"},
	},
	{
		name: "a terminal failure ends coverage without a gap",
		script: func(r *Recorder) {
			r.Offer(readyEvent("alpha", scriptAt))
			r.Offer(messageEvent("alpha", "a1", scriptAt))
			r.Offer(chatserviceFailed(scriptAt))
		},
		// T-209 flipped this: the record received first is now stored before
		// coverage ends, not after.
		want: []string{"begin:alpha", "append:1", "end:clean=false", "end:clean=true"},
	},
	{
		name: "a part stores what was received before ending the channel's coverage",
		script: func(r *Recorder) {
			r.Offer(readyEvent("alpha", scriptAt))
			r.Offer(messageEvent("alpha", "a1", scriptAt))
			r.PartChannel("alpha", scriptAt)
		},
		want: []string{"begin:alpha", "append:1", "end_channel:alpha", "end:clean=true"},
	},
	{
		name: "stop ends coverage without a gap",
		script: func(r *Recorder) {
			r.Offer(readyEvent("alpha", scriptAt))
			r.Stop(scriptAt)
		},
		want: []string{"begin:alpha", "end:clean=false", "end:clean=true"},
	},
}

func TestRecorderScript(t *testing.T) {
	for _, tt := range recorderScripts {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{}
			r := openFake(t, store, "alpha")
			tt.script(r)

			if err := r.Close(); err != nil {
				t.Fatal(err)
			}

			if got := store.recorded(); !slices.Equal(got, tt.want) {
				t.Fatalf("store calls = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRecorderOverflowGaps pins addendum rule 3: gaps for ready channels
// only, coverage kept, and the count only when one channel is ready.
func TestRecorderOverflowGaps(t *testing.T) {
	at := time.Now().UTC()
	tests := []struct {
		name  string
		ready []string
		want  []string
	}{
		{name: "no ready channel", want: nil},
		{name: "one ready channel carries the count", ready: []string{"alpha"}, want: []string{"alpha lost=4"}},
		{name: "two ready channels carry no count", ready: []string{"alpha", "beta"}, want: []string{"alpha lost=-", "beta lost=-"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{}
			r := openFake(t, store, "alpha", "beta", "gamma")
			for _, channel := range tt.ready {
				r.Offer(readyEvent(channel, at))
			}
			r.Offer(overflowEvent(at, at.Add(time.Second), 4))

			if err := r.Close(); err != nil {
				t.Fatal(err)
			}

			var got []string
			for _, gap := range store.storedGaps() {
				lost := "-"
				if gap.Lost != nil {
					lost = fmt.Sprint(*gap.Lost)
				}
				if gap.Cause != "upstream_overflow" || !gap.Start.Equal(at) || !gap.End.Equal(at.Add(time.Second+time.Nanosecond)) {
					t.Errorf("gap = %+v, want upstream_overflow from the event's Since to 1ns after its At", gap)
				}
				got = append(got, gap.Channel+" lost="+lost)
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("gaps = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRecorderRejectsInvalidOverflow pins the addendum rule 3 input checks:
// a zero or inverted interval or a count above MaxInt64 ends capture.
func TestRecorderRejectsInvalidOverflow(t *testing.T) {
	at := time.Now().UTC()
	tests := []struct {
		name  string
		event func() (since, until time.Time, lost uint64)
	}{
		{name: "zero since", event: func() (time.Time, time.Time, uint64) { return time.Time{}, at, 1 }},
		{name: "zero at", event: func() (time.Time, time.Time, uint64) { return at, time.Time{}, 1 }},
		{name: "inverted", event: func() (time.Time, time.Time, uint64) { return at.Add(time.Second), at, 1 }},
		{name: "count above MaxInt64", event: func() (time.Time, time.Time, uint64) { return at, at, 1 << 63 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{}
			r := openFake(t, store, "alpha")
			r.Offer(readyEvent("alpha", at))
			r.Offer(overflowEvent(tt.event()))

			if err := <-r.Errors(); !errors.Is(err, ErrInvalidLoss) {
				t.Fatalf("Errors() = %v, want ErrInvalidLoss", err)
			}
			if err := r.Close(); !errors.Is(err, ErrInvalidLoss) {
				t.Fatalf("Close() = %v, want ErrInvalidLoss", err)
			}
			want := []string{"begin:alpha", "gap:alpha:recorder_storage_failure", "end:clean=false"}
			if got := store.recorded(); !slices.Equal(got, want) {
				t.Fatalf("store calls = %q, want %q", got, want)
			}
		})
	}
	store := &fakeStore{}
	r := openFake(t, store, "alpha")
	r.Offer(overflowEvent(at, at, 1<<63-1))
	if err := r.Close(); err != nil {
		t.Fatalf("an equal interval with count MaxInt64 was refused: %v", err)
	}
}

// TestRecorderFailureSurfacesOnErrors carries the SHELL-005 pin: a recorder
// failure is never lost. The recorder reports its own failures on Errors, so
// no caller has to forward them.
func TestRecorderFailureSurfacesOnErrors(t *testing.T) {
	store := &fakeStore{appendErr: errors.New("disk full")}
	r := openFake(t, store, "alpha")
	r.Offer(messageEvent("alpha", "a1", time.Now().UTC()))

	if err := <-r.Errors(); err == nil || err.Error() != "disk full" {
		t.Fatalf("Errors() = %v, want the storage failure", err)
	}
	if err := r.Close(); err == nil || err.Error() != "disk full" {
		t.Fatalf("Close() = %v, want the storage failure", err)
	}
	if _, open := <-r.Errors(); open {
		t.Fatal("Errors() still open after Close")
	}
}

// TestRecorderQueueOverflowEndsCaptureUnclean pins the full-queue contract:
// Offer never waits, the first refused command ends capture with ErrOverflow,
// queued records are still stored, and the gap cause is recorder_overflow.
// While a batch commits, the bound is the next batch plus a full queue:
// queueSize + 2*BatchSize events fit and one more ends capture. On the fake
// clock the run goroutine has filled the next batch before the queue fills.
func TestRecorderQueueOverflowEndsCaptureUnclean(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "append:100", gate: make(chan struct{}), entered: make(chan struct{}, 1)}
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		r.Offer(readyEvent("alpha", at))
		offerMessages(r, "first", BatchSize, at)
		<-store.entered
		offerMessages(r, "next", BatchSize, at)
		synctest.Wait()
		offerMessages(r, "queued", queueSize, at)
		synctest.Wait()
		select {
		case err := <-r.Errors():
			t.Fatalf("Errors() = %v at the bound, want no failure yet", err)
		default:
		}
		r.Offer(messageEvent("alpha", "over", at))

		if err := <-r.Errors(); !errors.Is(err, ErrOverflow) {
			t.Fatalf("Errors() = %v, want ErrOverflow", err)
		}
		close(store.gate)
		if err := r.Close(); !errors.Is(err, ErrOverflow) {
			t.Fatalf("Close() = %v, want ErrOverflow", err)
		}
		calls := store.recorded()
		if !slices.Contains(calls, "gap:alpha:recorder_overflow") || calls[len(calls)-1] != "end:clean=false" {
			t.Fatalf("store calls = %q, want a recorder_overflow gap and an unclean end", calls)
		}
	})
}

// TestRecorderAbsorbsBurstWhileCommitsLag pins PERF-015's queue sizing on a
// fake clock, so host load cannot decide it: 2,000 events at 2,000/s (20
// every 10 ms) survive a first commit that runs 500 ms, twice the 250 ms
// queueSize is sized from, while every later commit keeps the 2,000
// records/s ingest objective (50 ms a batch). The first batch is complete
// at 50 ms and its gate opens at 500 ms, so with its own 50 ms that commit
// ends at 550 ms. burst_test.go runs the same burst against real SQLite.
func TestRecorderAbsorbsBurstWhileCommitsLag(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const burst, perTick, gateOpens = 2_000, 20, 500 * time.Millisecond
		store := &fakeStore{gateCall: "append:100", gate: make(chan struct{}), commitDelay: 50 * time.Millisecond}
		time.AfterFunc(gateOpens, func() { close(store.gate) })
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		r.Offer(readyEvent("alpha", at))
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for sent := 0; sent < burst; sent += perTick {
			<-ticker.C
			offerMessages(r, fmt.Sprint("burst", sent, "-"), perTick, at)
		}

		if err := r.Close(); err != nil {
			t.Fatalf("recorder ended with %v after the burst", err)
		}
		if stored := appendedRecords(store.recorded()); stored != burst {
			t.Fatalf("stored %d records, want %d", stored, burst)
		}
	})
}

// offerMessages offers count messages to alpha, with ids prefix0, prefix1...
func offerMessages(r *Recorder, prefix string, count int, at time.Time) {
	for i := range count {
		r.Offer(messageEvent("alpha", fmt.Sprint(prefix, i), at))
	}
}

// appendedRecords sums the record counts of the append calls in calls.
func appendedRecords(calls []string) int {
	total := 0
	for _, call := range calls {
		var count int
		if _, err := fmt.Sscanf(call, "append:%d", &count); err == nil {
			total += count
		}
	}
	return total
}

// TestRecorderBatchesWhileCommitting pins PERF-015's double buffer: while a
// batch commits, the run goroutine keeps draining the queue into the next
// batch, and the store still sees every call in event order.
func TestRecorderBatchesWhileCommitting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "append:100", gate: make(chan struct{}), entered: make(chan struct{}, 1)}
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		r.Offer(readyEvent("alpha", at))
		offerMessages(r, "first", BatchSize, at)
		<-store.entered
		offerMessages(r, "next", BatchSize-1, at)

		synctest.Wait()
		if queued := len(r.queue); queued != 0 {
			t.Fatalf("%d commands still queued while a batch commits, want 0", queued)
		}
		r.Offer(overflowEvent(at, at.Add(time.Second), 1))
		close(store.gate)
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}

		want := []string{"begin:alpha", "append:100", "append:99", "gap:alpha:upstream_overflow", "end:clean=true"}
		if got := store.recorded(); !slices.Equal(got, want) {
			t.Fatalf("store calls = %q, want %q", got, want)
		}
	})
}

// TestRecorderControlDoesNotWaitOnStoreIO pins DATA-016: while the run
// goroutine is stuck in a store write, Offer and the control calls return
// at once instead of waiting on the store. On the fake clock the 10 ms
// deadline passes only if the hand-off itself blocks, not when a loaded host
// is slow to schedule it.
func TestRecorderControlDoesNotWaitOnStoreIO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "begin:alpha", gate: make(chan struct{}), entered: make(chan struct{}, 1)}
		r := openFake(t, store, "alpha")
		defer r.Close()
		defer close(store.gate)
		r.Offer(readyEvent("alpha", time.Now().UTC()))
		<-store.entered

		returned := make(chan struct{})
		go func() {
			defer close(returned)
			r.Offer(messageEvent("alpha", "m1", time.Now().UTC()))
			r.PartChannel("alpha", time.Now().UTC())
			r.JoinChannel("alpha")
			r.Stop(time.Now().UTC())
		}()
		select {
		case <-returned:
		case <-time.After(10 * time.Millisecond):
			t.Fatal("hand-off waited on a blocked store write")
		}
	})
}

// TestRecorderObserveWaitsForRoom pins the headless hand-off: Observe waits
// for queue room instead of ending capture, and gives up with its context.
func TestRecorderObserveWaitsForRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "begin:alpha", gate: make(chan struct{}), entered: make(chan struct{}, 1)}
		r := openFake(t, store, "alpha")
		ctx := t.Context()
		if err := r.Observe(ctx, readyEvent("alpha", time.Now().UTC())); err != nil {
			t.Fatal(err)
		}
		<-store.entered
		for range queueSize {
			if err := r.Observe(ctx, messageEvent("alpha", "m", time.Now().UTC())); err != nil {
				t.Fatal(err)
			}
		}
		waiting, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
		defer cancel()
		if err := r.Observe(waiting, messageEvent("alpha", "m", time.Now().UTC())); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Observe on a full queue = %v, want its context's error", err)
		}
		close(store.gate)
		if err := r.Close(); err != nil {
			t.Fatalf("Close() = %v; a full queue must not end headless capture", err)
		}
		if err := r.Observe(ctx, messageEvent("alpha", "m", time.Now().UTC())); !errors.Is(err, ErrStopped) {
			t.Fatalf("Observe after Close = %v, want ErrStopped", err)
		}
	})
}

// TestRecorderChannelCapKeepsItsText pins the 100-channel cap and its
// wording (NET-017).
func TestRecorderChannelCapKeepsItsText(t *testing.T) {
	names := make([]string, 101)
	for i := range names {
		names[i] = fmt.Sprintf("channel%d", i)
	}
	channels := mustChannels(t, names...)
	const want = "recorder attachment requires explicit channels"
	if _, err := Open(t.Context(), &fakeStore{}, channels, automation.TransportIRC, Options{}); err == nil || err.Error() != want {
		t.Fatalf("recorder over the cap: %v", err)
	}
	if _, err := Open(t.Context(), &fakeStore{}, channels[:100], "smoke", Options{}); err == nil || err.Error() != want {
		t.Fatalf("recorder with an unknown transport: %v", err)
	}
	if _, err := Open(t.Context(), &fakeStore{}, nil, automation.TransportIRC, Options{}); err == nil || err.Error() != want {
		t.Fatalf("recorder without channels: %v", err)
	}
}

// TestRecorderHeartbeatFollowsDurableRecords pins the heartbeat ADR 0008
// relies on (T-209): a heartbeat comes only after every record handed over
// before it is durable, so a follow that waits for a heartbeat past its
// until cannot miss a record received before the until. On the fake clock
// the first batch's commit is still blocked when the 2 s heartbeat is due,
// with a second record batched behind it.
func TestRecorderHeartbeatFollowsDurableRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "append:1", gate: make(chan struct{}), entered: make(chan struct{}, 1), beats: true}
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		r.Offer(readyEvent("alpha", at))
		r.Offer(messageEvent("alpha", "m1", at))
		<-store.entered // the 100 ms flush commits m1 and blocks
		r.Offer(messageEvent("alpha", "m2", time.Now().UTC()))
		synctest.Sleep(history.HeartbeatInterval)
		close(store.gate)
		synctest.Wait()

		got := store.recorded()
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if want := []string{"begin:alpha", "append:1", "append:1", "heartbeat"}; !slices.Equal(got, want) {
			t.Fatalf("store calls = %q, want %q", got, want)
		}
	})
}

// TestCaptureRecorderCloseStopsFlusher is the leak check for the commit
// goroutine the flush ticker starts. The bubble deadlocks if Close leaves
// that goroutine blocked in AppendBatch.
func TestCaptureRecorderCloseStopsFlusher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{commitDelay: time.Second}
		recorder := openFake(t, store, "alpha")
		at := time.Now().UTC()
		recorder.Offer(readyEvent("alpha", at))
		recorder.Offer(messageEvent("alpha", "m1", at))
		synctest.Sleep(FlushInterval)

		if err := recorder.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
	})
}

type noopPruner struct{}

func (noopPruner) Prune(context.Context, history.Retention, bool) (history.PruneReport, error) {
	return history.PruneReport{}, nil
}

func TestOpenValidatesMaintenance(t *testing.T) {
	channels := mustChannels(t, "alpha")
	invalid := []struct {
		name string
		m    *Maintenance
	}{
		{name: "nil store", m: &Maintenance{Interval: time.Second}},
		{name: "zero interval", m: &Maintenance{Store: noopPruner{}, Interval: 0}},
		{name: "negative interval", m: &Maintenance{Store: noopPruner{}, Interval: -time.Second}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Open(t.Context(), &fakeStore{}, channels, automation.TransportIRC, Options{Maintenance: tc.m}); err == nil {
				t.Fatalf("Open accepted invalid maintenance %+v", tc.m)
			}
		})
	}
	r, err := Open(t.Context(), &fakeStore{}, channels, automation.TransportIRC, Options{
		Maintenance: &Maintenance{Store: noopPruner{}, Interval: time.Hour},
	})
	if err != nil {
		t.Fatalf("Open rejected valid maintenance: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRecorderObserveRejectedOnceShutdownBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "end:clean=true", gate: make(chan struct{}), entered: make(chan struct{}, 1)}
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		if err := r.Observe(t.Context(), readyEvent("alpha", at)); err != nil {
			t.Fatal(err)
		}
		closed := make(chan error, 1)
		go func() { closed <- r.Close() }()
		<-store.entered

		// Drain has finished and EndCapture is still running (r.done is open).
		// Observe must reject late events instead of queuing them post-drain.
		if err := r.Observe(t.Context(), messageEvent("alpha", "late", at)); !errors.Is(err, ErrStopped) {
			t.Fatalf("Observe during shutdown = %v, want ErrStopped", err)
		}
		close(store.gate)
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if got := len(r.queue); got != 0 {
			t.Fatalf("queue still holds %d undrained commands after Close", got)
		}
	})
}

func TestRecorderObserveBlockedOnFullQueueUnblocksOnClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{gateCall: "begin:alpha", gate: make(chan struct{}), entered: make(chan struct{}, 1)}
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		if err := r.Observe(t.Context(), readyEvent("alpha", at)); err != nil {
			t.Fatal(err)
		}
		<-store.entered
		for range queueSize {
			if err := r.Observe(t.Context(), messageEvent("alpha", "m", at)); err != nil {
				t.Fatal(err)
			}
		}
		observeErr := make(chan error, 1)
		go func() {
			observeErr <- r.Observe(t.Context(), messageEvent("alpha", "blocked", at))
		}()
		synctest.Wait()

		// Close marks the recorder stopped before it waits for the run
		// goroutine, which the gate still holds with the queue full, so the
		// blocked Observe can only see the stop. Opening the gate first would
		// let the run goroutine free a slot the blocked Observe could take.
		closed := make(chan error, 1)
		go func() { closed <- r.Close() }()
		synctest.Wait()
		if err := <-observeErr; !errors.Is(err, ErrStopped) {
			t.Fatalf("blocked Observe = %v, want ErrStopped", err)
		}
		close(store.gate)
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
	})
}

func TestRecorderContextDeadlineExceededIsCleanShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{
			beats: true,
			heartbeatFn: func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), history.HeartbeatInterval+50*time.Millisecond)
		defer cancel()
		r, err := Open(ctx, store, mustChannels(t, "alpha"), automation.TransportIRC, Options{})
		if err != nil {
			t.Fatal(err)
		}
		r.Offer(readyEvent("alpha", time.Now().UTC()))
		synctest.Sleep(history.HeartbeatInterval + 100*time.Millisecond)

		if err := r.Close(); err != nil {
			t.Fatalf("Close() = %v, want clean shutdown on DeadlineExceeded", err)
		}
		if gaps := store.storedGaps(); len(gaps) != 0 {
			t.Fatalf("gaps = %+v, want none on clean DeadlineExceeded shutdown", gaps)
		}
		if calls := store.recorded(); calls[len(calls)-1] != "end:clean=true" {
			t.Fatalf("store calls = %q, want clean end", calls)
		}
	})
}

func TestRecorderShutdownBudgetCancelsStuckInFlightCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{}, 1)
		store := &fakeStore{
			appendFn: func(ctx context.Context, _ []automation.Record) error {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-ctx.Done()
				return ctx.Err()
			},
		}
		r := openFake(t, store, "alpha")
		at := time.Now().UTC()
		r.Offer(readyEvent("alpha", at))
		r.Offer(messageEvent("alpha", "stuck", at))
		synctest.Sleep(FlushInterval)
		<-entered

		start := time.Now()
		err := r.Close()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Close() = %v, want context.Canceled from ShutdownBudget", err)
		}
		if elapsed := time.Since(start); elapsed != ShutdownBudget {
			t.Fatalf("Close() waited %v, want ShutdownBudget (%v)", elapsed, ShutdownBudget)
		}
		synctest.Wait()
	})
}

func TestWriterClearsBuffersAndComputesEarliestReceivedAt(t *testing.T) {
	store := &fakeStore{}
	w := newWriter(store, automation.TransportIRC, map[string]bool{"alpha": true}, Options{})
	base := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	rec := automation.Record{
		ID:         "m1",
		Text:       "retained",
		Reply:      &automation.Reply{ParentID: "p1", Text: "parent"},
		ReceivedAt: base.Add(-2 * time.Second),
	}
	w.pending = append(w.pending, rec)
	if err := w.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(w.pending) != 0 || w.pending[:1][0].Reply != nil || w.pending[:1][0].Text != "" {
		t.Fatalf("flush left stale reference in w.pending backing array: %+v", w.pending[:1][0])
	}

	w.inflight = append(w.inflight, rec)
	if err := w.settled(nil); err != nil {
		t.Fatal(err)
	}
	if len(w.inflight) != 0 || w.inflight[:1][0].Reply != nil || w.inflight[:1][0].Text != "" {
		t.Fatalf("settled left stale reference in w.inflight backing array: %+v", w.inflight[:1][0])
	}

	inflight := []automation.Record{{ReceivedAt: base.Add(-time.Second)}, {}}
	pending := []automation.Record{{ReceivedAt: base.Add(-3 * time.Second)}}
	got := earliestReceivedAt(earliestReceivedAt(base, inflight), pending)
	if !got.Equal(base.Add(-3 * time.Second)) {
		t.Fatalf("earliestReceivedAt = %v, want %v", got, base.Add(-3*time.Second))
	}
	if !raceEnabled {
		allocs := testing.AllocsPerRun(50, func() {
			start := earliestReceivedAt(base, inflight)
			_ = earliestReceivedAt(start, pending)
		})
		if allocs != 0 {
			t.Fatalf("earliestReceivedAt allocs = %v, want 0", allocs)
		}
	}
}

func TestOpenRejectsNilStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, err := Open(t.Context(), nil, mustChannels(t, "alpha"), automation.TransportIRC, Options{})
		if err == nil || r != nil {
			t.Fatalf("Open(nil store) = (%v, %v), want nil recorder and error", r, err)
		}
		synctest.Wait()
	})
}
