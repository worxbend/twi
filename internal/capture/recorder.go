package capture

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// BatchSize is how many records one durable write commits.
	BatchSize = history.MaxBatch
	// FlushInterval bounds how long a quiet partial batch waits.
	FlushInterval = 100 * time.Millisecond
	// ShutdownBudget bounds the final drain, flush and coverage end.
	ShutdownBudget = 3 * time.Second
	// queueSize is how many commands wait for the run goroutine. It covers
	// 2,000 events/s for twice a 250 ms commit; the slowest commit measured
	// on a loaded host took 189 ms (docs/history-performance.md). With the
	// batch filling and the batch committing, a recorder buffers at most
	// queueSize + 2*BatchSize events.
	queueSize = 1024
)

var (
	// ErrOverflow ends capture when the command queue is full.
	ErrOverflow = errors.New("recorder attachment queue full")
	// ErrStopped reports a hand-off to a recorder that no longer runs.
	ErrStopped = errors.New("capture recorder stopped")
	// ErrInvalidLoss rejects an overflow gap with a zero or inverted interval
	// or a count above MaxInt64.
	ErrInvalidLoss = errors.New("invalid recorder loss interval or count")
	errStore       = errors.New("recorder requires a history store")
	errChannels    = errors.New("recorder attachment requires explicit channels")
	errMaintenance = errors.New("recorder maintenance requires store and positive interval")
)

// Persisted gap causes for recorder failures (ADR 0008 addendum rule 5).
const (
	causeStorageFailure = "recorder_storage_failure"
	causeOverflow       = "recorder_overflow"
)

// command is one unit of work for the run goroutine.
type command func(ctx context.Context, w *writer) error

// Recorder turns chatservice events into history writes.
//
// Ownership: the run goroutine, started by Open, owns the store and every
// writer field. Callers hand it commands through a bounded queue, so no
// caller ever waits on store I/O except through Observe, which waits only
// for queue room. The run goroutine hands each full batch to one commit
// goroutine at a time and keeps draining the queue meanwhile; it waits for
// that commit before any other store call and before it exits, so store
// calls never overlap. The run goroutine closes errors and done when it exits;
// Close is idempotent and waits for done. A terminal failure is reported
// once on Errors and again by Close.
type Recorder struct {
	w         *writer
	queue     chan command
	errors    chan error
	done      chan struct{}
	stopping  chan struct{}
	cancel    context.CancelFunc
	observers sync.WaitGroup
	mu        sync.Mutex // guards the fields below
	stopped   bool
	failure   error
	// failedAt is when a failure outside the run goroutine stopped capture;
	// records were lost from then on.
	failedAt time.Time
}

// Open starts a recorder over store for an explicit selection. channels are
// already parsed; Open does not parse them again. ctx bounds the recorder's
// lifetime; Close ends it earlier. The caller keeps owning store and closes
// it after Close returns.
func Open(ctx context.Context, store history.CaptureWriter, channels []twitch.Channel, transport automation.Transport, opts Options) (*Recorder, error) {
	if store == nil {
		return nil, errStore
	}
	selected, err := selection(channels, transport, opts.AllowEmptySelection)
	if err != nil {
		return nil, err
	}
	if opts.Maintenance != nil && (opts.Maintenance.Store == nil || opts.Maintenance.Interval <= 0) {
		return nil, errMaintenance
	}
	run, cancel := context.WithCancel(ctx)
	r := &Recorder{
		w:        newWriter(store, transport, selected, opts),
		queue:    make(chan command, queueSize),
		errors:   make(chan error, 1),
		done:     make(chan struct{}),
		stopping: make(chan struct{}),
		cancel:   cancel,
	}
	go r.run(run)
	return r, nil
}

func channelLimit(transport automation.Transport) int {
	if transport == automation.TransportEventSub {
		return twitch.MaxEventSubReadChannels
	}
	return twitch.MaxJoinedChannels
}

func selection(channels []twitch.Channel, transport automation.Transport, allowEmpty bool) (map[string]bool, error) {
	if !transport.IsReader() || (!allowEmpty && len(channels) == 0) || len(channels) > channelLimit(transport) {
		return nil, errChannels
	}
	selected := make(map[string]bool, len(channels))
	for _, channel := range channels {
		if !channel.Valid() {
			return nil, twitch.ErrInvalidChannel
		}
		selected[channel.String()] = true
	}
	return selected, nil
}

func newSessionID(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
}

// Errors reports the terminal recording failure, then closes.
func (r *Recorder) Errors() <-chan error { return r.errors }

// Observe hands e to the run goroutine, waiting for queue room until ctx
// ends. A headless reader counts what it cannot buffer as upstream
// overflow, so waiting turns a slow disk into a gap instead of ending capture.
func (r *Recorder) Observe(ctx context.Context, e chatservice.Event) error {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return ErrStopped
	}
	r.observers.Add(1)
	r.mu.Unlock()
	defer r.observers.Done()

	select {
	case <-r.stopping:
		return ErrStopped
	default:
	}
	select {
	case r.queue <- observe(e):
		return nil
	case <-r.stopping:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Offer hands e to the run goroutine without waiting, for an event loop that
// also feeds the UI. A full queue ends capture with ErrOverflow.
func (r *Recorder) Offer(e chatservice.Event) { r.enqueue(observe(e)) }

// PartChannel ends channel's coverage at at and stops capturing it until
// JoinChannel.
func (r *Recorder) PartChannel(channel string, at time.Time) {
	r.enqueue(func(ctx context.Context, w *writer) error { return w.part(ctx, channel, at) })
}

// JoinChannel adds channel to capture (up to the transport's channel limit)
// and captures it from its next ready event under the same session.
func (r *Recorder) JoinChannel(channel string) {
	r.enqueue(func(_ context.Context, w *writer) error { w.join(channel); return nil })
}

// Stop ends every open coverage interval at at, unclean and without a gap:
// the transport generation stopped. A later ready event starts a new one.
func (r *Recorder) Stop(at time.Time) {
	r.enqueue(func(ctx context.Context, w *writer) error { return w.end(ctx, at) })
}

// Close stops the recorder, stores what was queued, ends coverage (clean
// unless capture failed) and returns the terminal failure.
func (r *Recorder) Close() error {
	r.mu.Lock()
	r.markStoppedLocked()
	r.mu.Unlock()
	r.cancel()
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failure
}

// markStoppedLocked transitions the recorder to stopped once and unblocks any
// Observe caller waiting for queue room. Caller must hold r.mu.
func (r *Recorder) markStoppedLocked() {
	if r.stopped {
		return
	}
	r.stopped = true
	close(r.stopping)
}

func observe(e chatservice.Event) command {
	return func(ctx context.Context, w *writer) error { return w.observe(ctx, e) }
}

// enqueue never waits. Commands after a stop are dropped: the stop was
// either Close or a failure already reported on Errors.
func (r *Recorder) enqueue(cmd command) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	select {
	case r.queue <- cmd:
	default:
		r.markStoppedLocked()
		r.failure = ErrOverflow
		r.failedAt = time.Now().UTC()
		r.report(ErrOverflow)
		r.cancel()
	}
}

// report never waits: errors holds one failure and nobody may be reading.
func (r *Recorder) report(err error) {
	select {
	case r.errors <- err:
	default:
	}
}

func (r *Recorder) run(ctx context.Context) {
	defer close(r.done)
	defer close(r.errors)
	failure := r.w.loop(ctx, r.queue)
	if ctx.Err() != nil && errors.Is(failure, ctx.Err()) {
		failure = nil
	}
	r.finish(failure)
}

// finish runs once the loop ends. A storage failure skips the drain: the
// store just refused a write. Otherwise queued commands still apply.
func (r *Recorder) finish(failure error) {
	end, cancel := context.WithTimeout(context.Background(), ShutdownBudget)
	defer cancel()
	r.mu.Lock()
	r.markStoppedLocked()
	external, failedAt := r.failure, r.failedAt
	r.mu.Unlock()
	r.observers.Wait()
	if failure == nil {
		failure = r.w.drain(end, r.queue)
	}
	cause := causeStorageFailure
	if failure == nil && errors.Is(external, ErrOverflow) {
		cause = causeOverflow
	}
	ended := time.Now().UTC()
	finishErr := failure
	if failure != nil || external != nil {
		finishErr = errors.Join(failure, r.w.failureGaps(end, cause, failedAt, ended))
	}
	finishErr = errors.Join(finishErr, r.w.store.EndCapture(end, r.w.session, ended, failure == nil && external == nil))
	if finishErr == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure != nil {
		r.failure = errors.Join(r.failure, finishErr)
		return
	}
	r.failure = finishErr
	r.report(finishErr)
}
