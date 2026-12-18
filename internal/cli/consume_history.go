package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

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
		dataDiagnostic(stderr, o.dataOptions, "invalid_arguments", err)
		return exitUsage
	}
	store, err := d.openHistoryReader(ctx, o.historyPath)
	if err != nil {
		return historyFailure(ctx, stderr, o.dataOptions, "history_unavailable", err)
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
	q := history.Query{Channels: []string(o.channels), Last: o.last, AllEvents: o.eventsAll(), AllowPartial: o.allowPartial}
	var err error
	if q.TimeField, err = history.ParseTimeField(o.timeField); err == nil && o.since != "" {
		q.Since, err = parseDataTime(o.since, start)
	}
	if err != nil {
		return q, err
	}
	if o.until != "" {
		if q.Until, err = parseDataTime(o.until, start); err != nil {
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

// historyFailure reports err under code and maps it to an exit code. A
// failure caused by the run's own cancellation is a clean exit.
func historyFailure(ctx context.Context, stderr io.Writer, o dataOptions, code string, err error) exitCode {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return exitOK
	}
	dataDiagnostic(stderr, o, code, err)
	return classifyHistoryError(err)
}

// historyLocalFailure reports a failure of the run's own output or cursor
// file under code. It is a local input/output failure whatever err wraps: a
// cursor file whose directory is missing fails with os.ErrNotExist, which
// classifyHistoryError would take for a missing store. A failure caused by
// the run's own cancellation is a clean exit.
func historyLocalFailure(ctx context.Context, stderr io.Writer, o dataOptions, code string, err error) exitCode {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return exitOK
	}
	dataDiagnostic(stderr, o, code, err)
	return exitLocalIO
}

// historyRun is the cli side of one consume --history replay: cursor
// resume, cursor-file checkpoints, output and diagnostics.
type historyRun struct {
	o                     consumeOptions
	stdout, stderr        io.Writer
	store                 history.Reader
	fingerprint, selector string
	since, until          time.Time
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
		return historyLocalFailure(ctx, h.stderr, h.o.dataOptions, "checkpoint_failed", err), false
	case h.o.offset == "" && h.o.last == 0 && h.o.since == "":
		dataDiagnostic(h.stderr, h.o.dataOptions, "invalid_arguments", errors.New("first cursor-file use requires initial selector"))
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

// Deliver writes r. A closed pipe or the run's cancellation stops the replay
// quietly.
func (h *historyRun) Deliver(ctx context.Context, r history.StoredRecord) (bool, error) {
	err := output.Write(h.stdout, r.Record, h.o.format, h.o.textOnly)
	if err != nil && (ctx.Err() != nil || errors.Is(err, syscall.EPIPE)) {
		return true, nil
	}
	return false, err
}

// Checkpoint replaces the cursor file, when there is one, with seq.
func (h *historyRun) Checkpoint(seq int64) error {
	if h.o.cursorFile == "" {
		return nil
	}
	return history.WriteCheckpoint(h.o.cursorFile, history.Checkpoint{SchemaVersion: 1, UUID: h.store.UUID(), Position: seq,
		Fingerprint: h.fingerprint, Selection: h.selector, Since: h.since, Until: h.until})
}

// Warn reports a replay warning; --quiet drops the informational event-time
// note.
func (h *historyRun) Warn(cause replay.Cause, err error) {
	if cause == replay.CauseEventTime && h.o.quiet {
		return
	}
	dataDiagnostic(h.stderr, h.o.dataOptions, historyCodes[cause], err)
}

func (h *historyRun) fail(ctx context.Context, code string, err error) exitCode {
	return historyFailure(ctx, h.stderr, h.o.dataOptions, code, err)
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
			return historyLocalFailure(ctx, h.stderr, h.o.dataOptions, historyCodes[failure.Cause], err)
		}
		code = historyCodes[failure.Cause]
	}
	return h.fail(ctx, code, err)
}
