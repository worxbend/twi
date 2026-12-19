// Package replay is the ADR 0008 snapshot-then-follow use case over the
// history ports: it fixes a snapshot, checks retention and capture coverage,
// replays the snapshot page by page, then follows newer records. The caller
// owns flags, cursor files, output encoding and exit codes.
package replay

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/history"
)

const (
	// pageSize is the record count of every snapshot and follow read.
	pageSize = 256
	// followPoll is how often a follow reads newer records and checks
	// recorder health.
	followPoll = 100 * time.Millisecond
)

// errEventTime notes that coverage describes observation time, so a
// since bound on event time cannot promise late events are present.
var errEventTime = errors.New("capture coverage describes observation time; late events may arrive later")

// Cause says why a replay warned or stopped.
type Cause uint8

const (
	// CauseIncomplete: retention, the tail selection or capture coverage
	// cannot vouch for the snapshot.
	CauseIncomplete Cause = iota + 1
	// CauseCaptureGap: recorders stopped covering a followed channel.
	CauseCaptureGap
	// CauseEventTime: the query bounds event time; see errEventTime.
	CauseEventTime
	// CauseRead: a history read failed.
	CauseRead
	// CauseCursor: the store no longer serves the replay position.
	CauseCursor
	// CauseCheckpoint: the sink failed to record a position.
	CauseCheckpoint
	// CauseDeliver: the sink failed to deliver a record.
	CauseDeliver
)

// Error is a replay failure and its cause. Its text is the cause error's
// text, so diagnostics read as the store or sink reported them.
type Error struct {
	Cause Cause
	Err   error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Sink receives a replay's output. Its methods run on the replay's
// goroutine, in sequence order.
//
// The replay checkpoints in groups: at the end of each page and of each
// follow poll that moved the position, and where it ends inside one, at
// the Count, when the sink stops and on cancellation. A sink may therefore
// hold the records it is given until the next Checkpoint and write them
// out together.
type Sink interface {
	// Deliver hands over one visible record. stop ends the replay without
	// error and without a checkpoint for r: the consumer is gone.
	Deliver(ctx context.Context, r history.StoredRecord) (stop bool, err error)
	// Checkpoint records that every record through seq was handled. A sink
	// that holds records writes them out first and records no position past
	// one it did not write in full. stop ends the replay without error: the
	// consumer is gone. An *Error keeps its cause, such as CauseDeliver for
	// the failed write of held records; any other error is CauseCheckpoint.
	Checkpoint(ctx context.Context, seq int64) (stop bool, err error)
	// Warn reports a condition the replay continues past.
	Warn(cause Cause, err error)
}

// Request is one replay.
type Request struct {
	// Query selects the records. Last selects a per-channel tail unless
	// the replay resumes.
	Query history.Query
	// From is the position the replay starts after.
	From int64
	// Resumed says From came from a cursor, so offset and tail selectors no
	// longer apply.
	Resumed bool
	// FromEnd starts a fresh replay at the snapshot's end.
	FromEnd bool
	// Follow keeps reading records appended after the snapshot.
	Follow bool
	// Start is when the run began: the coverage horizon of the snapshot
	// and the start of the followed interval.
	Start time.Time
	// Idle ends a follow after that long without a delivery; 0 never does.
	Idle time.Duration
	// Count ends the replay after that many deliveries; 0 never does.
	Count int
}

// Replayer runs replays over a history store's read ports.
type Replayer struct {
	r   history.Reader
	cov history.CoverageReader
	now func() time.Time
}

// New returns a Replayer reading records from r and coverage from cov,
// usually the same store.
func New(r history.Reader, cov history.CoverageReader) *Replayer {
	return &Replayer{r: r, cov: cov, now: time.Now}
}

// clock returns the current time from p.now, defaulting to time.Now when unset.
func (p *Replayer) clock() time.Time {
	if p == nil || p.now == nil {
		return time.Now()
	}
	return p.now()
}

// Run replays req into sink. A cancelled ctx ends it without error between
// records; every failure is an *Error.
func (p *Replayer) Run(ctx context.Context, req Request, sink Sink) error {
	if p == nil {
		return fail(CauseRead, errors.New("replay requires a replayer"))
	}
	if p.r == nil {
		return fail(CauseRead, errors.New("replay requires a history reader"))
	}
	if p.cov == nil {
		return fail(CauseRead, errors.New("replay requires a coverage reader"))
	}
	if sink == nil {
		return fail(CauseDeliver, errors.New("replay requires a sink"))
	}
	s := &session{Replayer: p, req: req, sink: sink, q: req.Query, position: req.From}
	tailReceived, err := s.resolveStart(ctx)
	if err != nil {
		return err
	}
	if err = s.verifyCoverage(ctx, tailReceived); err != nil {
		return err
	}
	s.lastOutput = p.clock()
	if done, err := s.snapshot(ctx); done || err != nil {
		return err
	}
	if !req.Follow {
		return nil
	}
	return s.follow(ctx)
}

// session is the state of one Run.
type session struct {
	*Replayer
	req  Request
	sink Sink
	q    history.Query
	// position is the scan position: every record through it was handled.
	position int64
	// end is the snapshot's high-water mark.
	end         int64
	lastOutput  time.Time
	lastWarning string
	delivered   int
}

func fail(cause Cause, err error) error { return &Error{Cause: cause, Err: err} }

func failIncompleteOrRead(err error) error {
	if errors.Is(err, history.ErrIncomplete) {
		return fail(CauseIncomplete, err)
	}
	return fail(CauseRead, err)
}

func failCursorOrRead(err error) error {
	if errors.Is(err, history.ErrCursorExpired) {
		return fail(CauseCursor, err)
	}
	return fail(CauseRead, err)
}

// tolerate warns about an incomplete-history err when the query allows
// partial history; otherwise it is the replay's failure. Any other error is a
// store read failure and is never tolerated.
func (s *session) tolerate(err error) error {
	if !errors.Is(err, history.ErrIncomplete) {
		return fail(CauseRead, err)
	}
	if !s.q.AllowPartial {
		return fail(CauseIncomplete, err)
	}
	s.sink.Warn(CauseIncomplete, err)
	return nil
}
