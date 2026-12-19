package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/replay"
	"github.com/worxbend/twi/internal/output"
)

// historyCodes are the diagnostic codes of replay warnings and failures.
var historyCodes = map[replay.Cause]string{
	replay.CauseIncomplete: "history_incomplete",
	replay.CauseCaptureGap: "capture_gap",
	replay.CauseEventTime:  "event_time_coverage",
	replay.CauseRead:       "history_failed",
	replay.CauseCursor:     "cursor_expired",
	replay.CauseCheckpoint: "checkpoint_failed",
	replay.CauseDeliver:    "output_failed",
}

func (d historyDeps) consumeHistory(ctx context.Context, o consumeOptions, start time.Time, stdout, stderr io.Writer) exitCode {
	q, err := historyQuery(o, start)
	if err != nil {
		dataflags.Diagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		return exitUsage
	}
	store, err := d.openHistoryReader(ctx, o.HistoryPath)
	if err != nil {
		return dataflags.HistoryFailure(ctx, stderr, o.dataOptions, "history_unavailable", err)
	}
	defer store.Close()
	run := &historyRun{o: o, stdout: stdout, stderr: stderr, store: store,
		fingerprint: history.SelectionFingerprint(q.Channels, o.timeField, o.events),
		selector:    history.SelectorKey(o.since, o.until, o.offset, o.last)}
	req := replay.Request{Query: q, FromEnd: o.offset == "end", Follow: o.follow, Start: start, Idle: o.idle, Count: o.count}
	if code, ok := run.resume(ctx, &req); !ok {
		return code
	}
	run.since, run.until = req.Query.Since, req.Query.Until
	return run.exit(ctx, replay.New(store, store).Run(ctx, req, run))
}

// historyQuery is the selection o names, with its time bounds resolved
// against start.
func historyQuery(o consumeOptions, start time.Time) (history.Query, error) {
	q := history.Query{Channels: []string(o.Channels), Last: o.last, AllEvents: o.eventsAll(), AllowPartial: o.allowPartial}
	var err error
	if q.TimeField, err = history.ParseTimeField(o.timeField); err == nil && o.since != "" {
		q.Since, err = dataflags.ParseTime(o.since, start)
	}
	if err != nil {
		return q, err
	}
	if o.until != "" {
		if q.Until, err = dataflags.ParseTime(o.until, start); err != nil {
			return q, err
		}
		if !q.Since.IsZero() && !q.Until.After(q.Since) {
			return q, fmt.Errorf("until must be after since")
		}
	}
	if q.Until.After(start) && !o.follow {
		return q, fmt.Errorf("future until requires follow")
	}
	return q, nil
}

// historyRun is the cli side of one consume --history replay: cursor
// resume, cursor-file checkpoints, output and diagnostics.
type historyRun struct {
	o                     consumeOptions
	stdout, stderr        io.Writer
	store                 history.Reader
	fingerprint, selector string
	since, until          time.Time
	held                  heldOutput
}

// resume points req at the --after cursor or the cursor file's position.
// ok is false when the run must end with code.
func (h *historyRun) resume(ctx context.Context, req *replay.Request) (code exitCode, ok bool) {
	if h.o.after != "" {
		position, err := history.DecodeCursor(h.o.after, h.store.UUID())
		if err == nil {
			err = h.store.ValidatePosition(ctx, position.Seq)
		}
		if err != nil {
			return h.fail(ctx, "cursor_expired", err), false
		}
		req.From, req.Resumed = position.Seq, true
	}
	if h.o.cursorFile == "" {
		return exitOK, true
	}
	cp, err := history.ReadCheckpoint(h.o.cursorFile)
	switch {
	case err == nil:
		return h.resumeCheckpoint(ctx, cp, req)
	case !errors.Is(err, os.ErrNotExist):
		return dataflags.HistoryLocalFailure(ctx, h.stderr, h.o.dataOptions, "checkpoint_failed", err), false
	case h.o.offset == "" && h.o.last == 0 && h.o.since == "":
		dataflags.Diagnostic(h.stderr, h.o.dataOptions, "invalid_arguments", errors.New("first cursor-file use requires initial selector"))
		return exitUsage, false
	}
	return exitOK, true
}

// resumeCheckpoint resumes from cp when it was written for this store and
// selection; a resumed run keeps cp's selector and time bounds.
func (h *historyRun) resumeCheckpoint(ctx context.Context, cp history.Checkpoint, req *replay.Request) (exitCode, bool) {
	if cp.UUID != h.store.UUID() || cp.Fingerprint != h.fingerprint {
		return h.fail(ctx, "cursor_expired", fmt.Errorf("%w: cursor file was written for another store or selection", history.ErrCursorExpired)), false
	}
	if err := h.store.ValidatePosition(ctx, cp.Position); err != nil {
		return h.fail(ctx, "cursor_expired", err), false
	}
	named := h.o.since != "" || h.o.until != "" || h.o.offset != "" || h.o.last > 0
	if named && cp.Selection != "" && cp.Selection != h.selector {
		return h.fail(ctx, "cursor_expired", fmt.Errorf("%w: cursor file was written for another selection", history.ErrCursorExpired)), false
	}
	h.selector = cp.Selection
	req.Query.Since, req.Query.Until = cp.Since, cp.Until
	req.From, req.Resumed = cp.Position, true
	return exitOK, true
}

// Deliver writes r, or holds it until the next checkpoint when there is a
// cursor file. A closed pipe or the run's cancellation stops the replay
// quietly.
func (h *historyRun) Deliver(ctx context.Context, r history.StoredRecord) (bool, error) {
	if h.o.cursorFile != "" {
		return false, h.held.add(r, h.o.Format, h.o.textOnly)
	}
	err := output.Write(h.stdout, r.Record, h.o.Format, h.o.textOnly)
	if err != nil && outputStopped(ctx, err) {
		return true, nil
	}
	return false, err
}

// Checkpoint writes the held output, then replaces the cursor file, when
// there is one, with seq. When the output fails part way the cursor file
// takes the last record written in full instead, so it never names output
// that was not written, and a closed pipe or the run's cancellation stops
// the replay quietly.
func (h *historyRun) Checkpoint(ctx context.Context, seq int64) (bool, error) {
	if h.o.cursorFile == "" {
		return false, nil
	}
	written, err := h.held.writeTo(h.stdout)
	if err == nil {
		return false, h.writeCursor(seq)
	}
	var cursorErr error
	if written > 0 {
		cursorErr = h.writeCursor(written)
	}
	if outputStopped(ctx, err) {
		return true, cursorErr
	}
	if cursorErr != nil {
		err = fmt.Errorf("%w; cursor file: %w", err, cursorErr)
	}
	return true, &replay.Error{Cause: replay.CauseDeliver, Err: err}
}

func (h *historyRun) writeCursor(seq int64) error {
	return history.WriteCheckpoint(h.o.cursorFile, history.Checkpoint{SchemaVersion: 1, UUID: h.store.UUID(), Position: seq,
		Fingerprint: h.fingerprint, Selection: h.selector, Since: h.since, Until: h.until})
}

// outputStopped reports whether the output failed with err because the
// reader closed the pipe or the run was cancelled.
func outputStopped(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, syscall.EPIPE)
}

// Warn reports a replay warning; --quiet drops the informational event-time
// note.
func (h *historyRun) Warn(cause replay.Cause, err error) {
	if cause == replay.CauseEventTime && h.o.Quiet {
		return
	}
	dataflags.Diagnostic(h.stderr, h.o.dataOptions, historyCodes[cause], err)
}

func (h *historyRun) fail(ctx context.Context, code string, err error) exitCode {
	return dataflags.HistoryFailure(ctx, h.stderr, h.o.dataOptions, code, err)
}

// exit maps the replay's result to an exit code. A capture gap was already
// reported as a warning when it stopped the follow. A failed output or
// cursor-file write is local input/output.
func (h *historyRun) exit(ctx context.Context, err error) exitCode {
	if err == nil {
		return exitOK
	}
	code := "history_failed"
	if failure, ok := errors.AsType[*replay.Error](err); ok {
		switch failure.Cause {
		case replay.CauseCaptureGap:
			return exitCoverage
		case replay.CauseCheckpoint, replay.CauseDeliver:
			return dataflags.HistoryLocalFailure(ctx, h.stderr, h.o.dataOptions, historyCodes[failure.Cause], err)
		}
		code = historyCodes[failure.Cause]
	}
	return h.fail(ctx, code, err)
}
