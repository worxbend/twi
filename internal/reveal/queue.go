package reveal

import (
	"slices"
	"time"

	"github.com/worxbend/twi/internal/render"
)

// Clock provides deterministic time for queues and tests.
type Clock interface {
	Now() time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now()
}

// CompletionReason explains why a reveal left the queue.
type CompletionReason string

const (
	CompletionImmediate CompletionReason = "immediate"
	CompletionFinished  CompletionReason = "finished"
	CompletionOverflow  CompletionReason = "overflow"
)

// CompletedReveal is returned when a reveal should be rendered statically.
type CompletedReveal struct {
	ID     string
	Rows   []render.Row
	Reason CompletionReason
}

// EnqueueResult describes the effect of adding a reveal to a queue.
type EnqueueResult struct {
	Queued    bool
	Complete  *CompletedReveal
	Overflow  []CompletedReveal
	QueueSize int
}

// AdvanceResult describes reveals completed during a queue tick.
type AdvanceResult struct {
	Changed   bool
	Completed []CompletedReveal
	QueueSize int
}

type queuedReveal struct {
	id       string
	sequence Sequence
}

// Queue holds a bounded set of active reveals.
type Queue struct {
	cfg       resolvedConfig
	clock     Clock
	items     []queuedReveal
	overflows int
}

// NewQueue creates a bounded reveal queue. A nil clock uses the system clock.
func NewQueue(cfg Config, clock Clock) *Queue {
	if clock == nil {
		clock = systemClock{}
	}
	return &Queue{
		cfg:   cfg.resolve(),
		clock: clock,
	}
}

// Enqueue adds rows to the reveal queue. In off mode, the reveal completes
// immediately and does not occupy queue capacity. If the queue is full, the
// oldest queued reveal is completed with CompletionOverflow and removed before
// the new reveal is accepted.
func (q *Queue) Enqueue(id string, rows []render.Row) EnqueueResult {
	now := q.clock.Now()
	sequence := newSequence(rows, q.cfg, now)
	if sequence.Done() {
		complete := completedReveal(id, &sequence, CompletionImmediate)
		return EnqueueResult{
			Complete:  &complete,
			QueueSize: len(q.items),
		}
	}

	result := EnqueueResult{Queued: true}
	for len(q.items) >= q.cfg.maxQueued {
		oldest := q.items[0]
		// Delete rather than re-slice, so the backing array does not keep
		// the completed reveal reachable (UI-025).
		q.items = slices.Delete(q.items, 0, 1)
		oldest.sequence.Complete()
		result.Overflow = append(result.Overflow, completedReveal(oldest.id, &oldest.sequence, CompletionOverflow))
		q.overflows++
	}
	q.items = append(q.items, queuedReveal{id: id, sequence: sequence})
	result.QueueSize = len(q.items)
	return result
}

// Advance moves every queued reveal according to the queue clock and removes
// any reveals that completed.
func (q *Queue) Advance() AdvanceResult {
	now := q.clock.Now()
	result := AdvanceResult{}
	queued := q.items
	active := q.items[:0]
	for i := range q.items {
		item := q.items[i]
		if item.sequence.Advance(now) {
			result.Changed = true
		}
		if item.sequence.Done() {
			result.Completed = append(result.Completed, completedReveal(item.id, &item.sequence, CompletionFinished))
			continue
		}
		active = append(active, item)
	}
	// The filter compacts in place; clear the leftover tail so completed
	// reveals are not kept reachable from the spare capacity (UI-025).
	clear(queued[len(active):])
	q.items = active
	result.QueueSize = len(q.items)
	return result
}

// Len returns the number of active queued reveals.
func (q *Queue) Len() int {
	return len(q.items)
}

// OverflowCount returns the total number of oldest reveals completed because
// the bounded queue was full.
func (q *Queue) OverflowCount() int {
	return q.overflows
}

// FrameOf returns the current partial frame of the queued reveal id, and
// whether the queue holds it. The rows are shared and read-only (see
// Sequence.Frame). It scans the queue, which holds at most MaxQueued reveals,
// so asking for every reveal's frame allocates no lookup map.
func (q *Queue) FrameOf(id string) ([]render.Row, bool) {
	for i := range q.items {
		if q.items[i].id == id {
			return q.items[i].sequence.Frame(), true
		}
	}
	return nil, false
}

// TickInterval is how often the queue's reveals take a step, so a caller that
// ticks at this rate never wakes without progress to show. It is zero in off
// mode, where reveals complete on arrival and never queue.
func (q *Queue) TickInterval() time.Duration {
	return q.cfg.interval
}

// ReplaceRows updates the rendered rows for an active reveal while preserving
// visible progress. It is intended for layout-stable asset updates, such as
// prepared image cells replacing fixed-width text fallbacks.
func (q *Queue) ReplaceRows(id string, rows []render.Row) bool {
	for i := range q.items {
		if q.items[i].id != id {
			continue
		}
		current := q.items[i].sequence
		next := newSequence(rows, q.cfg, current.lastAdvance)
		next.visibleUnits = current.visibleUnits
		if next.visibleUnits > len(next.units) {
			next.visibleUnits = len(next.units)
		}
		q.items[i].sequence = next
		return true
	}
	return false
}

func completedReveal(id string, sequence *Sequence, reason CompletionReason) CompletedReveal {
	sequence.Complete()
	return CompletedReveal{
		ID:     id,
		Rows:   sequence.Frame(),
		Reason: reason,
	}
}
