package replay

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
	"github.com/worxbend/twi/internal/history/historytest"
)

// coverage is a scripted history.CoverageReader. healthy sees its call
// number, starting at 1.
type coverage struct {
	retention error
	starts    map[string]time.Time
	startsErr error
	coverage  error
	checkFn   func(channels []string) error
	checked   []string
	healthy   func(call int) error
	calls     int
}

func (c *coverage) CheckCoverage(_ context.Context, channels []string, _, _ time.Time) error {
	c.checked = append(c.checked, channels...)
	if c.checkFn != nil {
		return c.checkFn(channels)
	}
	return c.coverage
}
func (c *coverage) CoverageStarts(context.Context, []string, int64) (map[string]time.Time, error) {
	return c.starts, c.startsErr
}
func (c *coverage) CheckRetention(context.Context, history.Query) error { return c.retention }
func (c *coverage) Healthy(context.Context, []string, time.Time) error {
	c.calls++
	if c.healthy == nil {
		return nil
	}
	return c.healthy(c.calls)
}

type warning struct {
	cause Cause
	err   error
}

// sink records what a replay hands it; stopAt stops at the delivery of
// that sequence and checkpointStopAt at its checkpoint, and checkpointErr
// fails every checkpoint.
type sink struct {
	delivered        []int64
	checkpoints      []int64
	warnings         []warning
	stopAt           int64
	checkpointStopAt int64
	checkpointErr    error
}

func (s *sink) Deliver(_ context.Context, r history.StoredRecord) (bool, error) {
	if r.Seq == s.stopAt {
		return true, nil
	}
	s.delivered = append(s.delivered, r.Seq)
	return false, nil
}
func (s *sink) Checkpoint(_ context.Context, seq int64) (bool, error) {
	if s.checkpointErr != nil {
		return true, s.checkpointErr
	}
	s.checkpoints = append(s.checkpoints, seq)
	return s.checkpointStopAt > 0 && seq == s.checkpointStopAt, nil
}
func (s *sink) Warn(cause Cause, err error) { s.warnings = append(s.warnings, warning{cause, err}) }

func memoryWith(t *testing.T, n int) *historytest.Memory {
	t.Helper()
	m := historytest.NewMemory()
	at := time.Now().UTC()
	for start := 0; start < n; start += history.MaxBatch {
		end := min(start+history.MaxBatch, n)
		records := make([]automation.Record, end-start)
		for i := range records {
			records[i] = automation.Record{Type: "message", ID: fmt.Sprint(start + i), Channel: automation.Channel{Login: "alpha"}, EventAt: at, ReceivedAt: at}
		}
		if _, err := m.AppendBatch(context.Background(), records); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func request() Request {
	return Request{Query: history.Query{Channels: []string{"alpha"}}, Start: time.Now()}
}

func TestSnapshotDeliversAndCheckpointsInOrder(t *testing.T) {
	m := memoryWith(t, 3)
	out := &sink{}
	if err := New(m, &coverage{}).Run(context.Background(), request(), out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.delivered, []int64{1, 2, 3}) {
		t.Fatalf("delivered %v", out.delivered)
	}
	if !slices.Equal(out.checkpoints, []int64{3, 3}) {
		t.Fatalf("checkpoints %v, want the page end and the snapshot end", out.checkpoints)
	}
}

func TestCountEndsReplayAfterItsLastCheckpoint(t *testing.T) {
	m := memoryWith(t, 3)
	out := &sink{}
	req := request()
	req.Count = 2
	if err := New(m, &coverage{}).Run(context.Background(), req, out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.delivered, []int64{1, 2}) || !slices.Equal(out.checkpoints, []int64{2}) {
		t.Fatalf("delivered %v checkpoints %v", out.delivered, out.checkpoints)
	}
}

func TestStoppedSinkGetsNoCheckpointForTheRefusedRecord(t *testing.T) {
	m := memoryWith(t, 3)
	out := &sink{stopAt: 2}
	if err := New(m, &coverage{}).Run(context.Background(), request(), out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.checkpoints, []int64{1}) {
		t.Fatalf("checkpoints %v", out.checkpoints)
	}
}

func TestOffsetEndStartsAtTheSnapshotEnd(t *testing.T) {
	m := memoryWith(t, 3)
	out := &sink{}
	req := request()
	req.FromEnd = true
	if err := New(m, &coverage{}).Run(context.Background(), req, out); err != nil {
		t.Fatal(err)
	}
	if len(out.delivered) != 0 || !slices.Equal(out.checkpoints, []int64{3}) {
		t.Fatalf("delivered %v checkpoints %v", out.delivered, out.checkpoints)
	}
}

func TestIncompleteRetentionFailsUnlessPartialAllowed(t *testing.T) {
	m := memoryWith(t, 1)
	pruned := fmt.Errorf("%w: pruned", history.ErrIncomplete)
	err := New(m, &coverage{retention: pruned}).Run(context.Background(), request(), &sink{})
	failure, ok := errors.AsType[*Error](err)
	if !ok || failure.Cause != CauseIncomplete || err.Error() != pruned.Error() || !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("error = %#v, want the incomplete-history cause with the store's text", err)
	}
	req := request()
	req.Query.AllowPartial = true
	out := &sink{}
	if err = New(m, &coverage{retention: pruned}).Run(context.Background(), req, out); err != nil {
		t.Fatal(err)
	}
	if len(out.warnings) != 1 || out.warnings[0].cause != CauseIncomplete || len(out.delivered) != 1 {
		t.Fatalf("warnings %v delivered %v", out.warnings, out.delivered)
	}
}

func TestEventTimeSinceWarnsThatCoverageIsObservationTime(t *testing.T) {
	m := memoryWith(t, 1)
	req := request()
	req.Query.Since = time.Now().Add(-time.Hour)
	out := &sink{}
	if err := New(m, &coverage{}).Run(context.Background(), req, out); err != nil {
		t.Fatal(err)
	}
	if len(out.warnings) != 1 || out.warnings[0].cause != CauseEventTime {
		t.Fatalf("warnings %v", out.warnings)
	}
}

func TestFollowStopsOnACaptureGapAfterWarningOnce(t *testing.T) {
	m := memoryWith(t, 1)
	gap := fmt.Errorf("%w: no healthy recorder for #alpha", history.ErrIncomplete)
	cov := &coverage{healthy: func(call int) error {
		if call == 1 {
			return nil
		}
		return gap
	}}
	req := request()
	req.Follow = true
	out := &sink{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := New(m, cov).Run(ctx, req, out)
	failure, ok := errors.AsType[*Error](err)
	if !ok || failure.Cause != CauseCaptureGap {
		t.Fatalf("error = %v, want a capture gap", err)
	}
	if len(out.warnings) != 1 || out.warnings[0].cause != CauseCaptureGap {
		t.Fatalf("warnings %v", out.warnings)
	}
}

func TestFollowEndsAfterIdle(t *testing.T) {
	m := memoryWith(t, 1)
	req := request()
	req.Follow = true
	req.Idle = time.Nanosecond
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := New(m, &coverage{}).Run(ctx, req, &sink{}); err != nil || ctx.Err() != nil {
		t.Fatalf("Run = %v, ctx %v; want a clean idle end", err, ctx.Err())
	}
}

// TestIdleFollowDoesNotCheckpointAgain pins RUN-3: a follow poll that
// reads nothing new leaves the sink's position alone, while one that scans
// past a filtered record still checkpoints it. consume --cursor-file
// rewrote and fsynced its cursor every poll while a channel was quiet.
// Health check 10 is the ninth poll's; it stores a record of another
// channel, and the idle end comes at the fiftieth poll. The snapshot
// checkpoints its page end and its end.
func TestIdleFollowDoesNotCheckpointAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := memoryWith(t, 1)
		var appendErr error
		cov := &coverage{healthy: func(call int) error {
			if call == 10 {
				other := automation.Record{Type: "message", ID: "other", Channel: automation.Channel{Login: "beta"}, EventAt: time.Now(), ReceivedAt: time.Now()}
				_, appendErr = m.AppendBatch(context.Background(), []automation.Record{other})
			}
			return nil
		}}
		req := request()
		req.Follow = true
		req.Idle = 50 * followPoll
		out := &sink{}
		if err := New(m, cov).Run(t.Context(), req, out); err != nil || appendErr != nil {
			t.Fatalf("Run = %v, append %v", err, appendErr)
		}
		if !slices.Equal(out.checkpoints, []int64{1, 1, 2}) || cov.calls != 50 {
			t.Fatalf("checkpoints %v after %d health checks, want [1 1 2] after 50", out.checkpoints, cov.calls)
		}
	})
}

// followPastUntil is a follow from the snapshot's end whose Until passed
// just before it started.
func followPastUntil() Request {
	req := request()
	req.Follow = true
	req.FromEnd = true
	req.Query.Until = req.Start.Add(-time.Millisecond)
	return req
}

// TestFollowPastUntilWaitsForALiveRecorder pins T-209: once Until has
// passed, a follow goes on while a live recorder has not heartbeated past
// Until, since its batch of earlier records may still commit. Healthy call
// 2 asks for a heartbeat past Until and call 3 for a live recorder; the
// recorder commits a record received before Until meanwhile, and its next
// heartbeat (call 5) passes Until.
func TestFollowPastUntilWaitsForALiveRecorder(t *testing.T) {
	m := memoryWith(t, 1)
	req := followPastUntil()
	notYet := fmt.Errorf("%w: no heartbeat past until", history.ErrIncomplete)
	var commitErr error
	cov := &coverage{healthy: func(call int) error {
		switch call {
		case 2:
			return notYet
		case 3:
			late := automation.Record{Type: "message", ID: "late", Channel: automation.Channel{Login: "alpha"}, EventAt: req.Query.Until.Add(-time.Millisecond)}
			_, commitErr = m.AppendBatch(context.Background(), []automation.Record{late})
		}
		return nil
	}}
	out := &sink{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := New(m, cov).Run(ctx, req, out); err != nil || ctx.Err() != nil || commitErr != nil {
		t.Fatalf("Run = %v, ctx %v, commit %v; want a clean end at Until", err, ctx.Err(), commitErr)
	}
	if !slices.Equal(out.delivered, []int64{2}) || cov.calls != 5 {
		t.Fatalf("delivered %v after %d health checks, want the late record after 5", out.delivered, cov.calls)
	}
}

// TestFollowPastUntilEndsWhenNoRecorderIsLive: a recorder that stopped
// stored what it held first, so nothing can still commit and the follow
// ends at once instead of waiting for a heartbeat that never comes.
func TestFollowPastUntilEndsWhenNoRecorderIsLive(t *testing.T) {
	stopped := fmt.Errorf("%w: no healthy recorder for #alpha", history.ErrIncomplete)
	cov := &coverage{healthy: func(call int) error {
		if call == 1 {
			return nil
		}
		return stopped
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := New(memoryWith(t, 1), cov).Run(ctx, followPastUntil(), &sink{}); err != nil || ctx.Err() != nil || cov.calls != 3 {
		t.Fatalf("Run = %v, ctx %v after %d health checks; want a clean end after 3", err, ctx.Err(), cov.calls)
	}
}

func TestFollowPastUntilFailsOnAHealthReadError(t *testing.T) {
	broken := errors.New("database is locked")
	cov := &coverage{healthy: func(call int) error {
		if call == 1 {
			return nil
		}
		return broken
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := New(memoryWith(t, 1), cov).Run(ctx, followPastUntil(), &sink{})
	failure, ok := errors.AsType[*Error](err)
	if !ok || failure.Cause != CauseRead || !errors.Is(err, broken) {
		t.Fatalf("Run = %v, want the read failure", err)
	}
}

type failingReader struct {
	history.Reader
	tailErr     error
	refreshErr  error
	validateErr error
}

func (r *failingReader) TailBoundary(ctx context.Context, q history.Query) (history.TailSelection, error) {
	if r.tailErr != nil {
		return history.TailSelection{}, r.tailErr
	}
	return r.Reader.TailBoundary(ctx, q)
}

func (r *failingReader) Refresh(ctx context.Context, rec history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	if r.refreshErr != nil {
		return history.StoredRecord{}, false, r.refreshErr
	}
	return r.Reader.Refresh(ctx, rec, all)
}

func (r *failingReader) ValidatePosition(ctx context.Context, seq int64) error {
	if r.validateErr != nil {
		return r.validateErr
	}
	return r.Reader.ValidatePosition(ctx, seq)
}

func assertCause(t *testing.T, err error, wantCause Cause, wantErr error) {
	t.Helper()
	failure, ok := errors.AsType[*Error](err)
	if !ok || failure.Cause != wantCause || !errors.Is(err, wantErr) {
		t.Fatalf("Run = %#v, want cause %v wrapping %v", err, wantCause, wantErr)
	}
}

func TestDBErrorsFailWithCauseReadEvenWhenPartialAllowed(t *testing.T) {
	dbErr := errors.New("database is locked")
	cases := []struct {
		name   string
		req    func() Request
		reader func(history.Reader) history.Reader
		cov    *coverage
	}{
		{
			name: "CheckRetention",
			req:  func() Request { r := request(); r.Query.AllowPartial = true; return r },
			cov:  &coverage{retention: dbErr},
		},
		{
			name: "CoverageStarts",
			req:  func() Request { r := request(); r.Query.AllowPartial = true; return r },
			cov:  &coverage{startsErr: dbErr},
		},
		{
			name: "CheckCoverage",
			req:  func() Request { r := request(); r.Query.AllowPartial = true; return r },
			cov:  &coverage{starts: map[string]time.Time{"alpha": time.Now()}, coverage: dbErr},
		},
		{
			name: "Healthy in resolveStart",
			req:  func() Request { r := request(); r.Follow = true; r.Query.AllowPartial = true; return r },
			cov:  &coverage{healthy: func(int) error { return dbErr }},
		},
		{
			name:   "TailBoundary in resolveStart",
			req:    func() Request { r := request(); r.Query.Last = 1; r.Query.AllowPartial = true; return r },
			reader: func(m history.Reader) history.Reader { return &failingReader{Reader: m, tailErr: dbErr} },
			cov:    &coverage{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r history.Reader = memoryWith(t, 1)
			if tc.reader != nil {
				r = tc.reader(r)
			}
			out := &sink{}
			err := New(r, tc.cov).Run(context.Background(), tc.req(), out)
			assertCause(t, err, CauseRead, dbErr)
			if len(out.warnings) != 0 {
				t.Fatalf("warnings = %v, want none for read error", out.warnings)
			}
		})
	}
}

func TestRefreshMapsCursorExpiryAndReadErrors(t *testing.T) {
	expired := fmt.Errorf("%w: pruned mid-replay", history.ErrCursorExpired)
	dbErr := errors.New("disk i/o error")
	for _, tc := range []struct {
		name  string
		err   error
		cause Cause
	}{
		{name: "cursor expired", err: expired, cause: CauseCursor},
		{name: "read error", err: dbErr, cause: CauseRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &failingReader{Reader: memoryWith(t, 1), refreshErr: tc.err}
			err := New(r, &coverage{}).Run(context.Background(), request(), &sink{})
			assertCause(t, err, tc.cause, tc.err)
		})
	}
}

func TestFollowValidatePositionClassifiesErrorsAndRunsBeforeUntil(t *testing.T) {
	dbErr := errors.New("database is locked")
	expired := fmt.Errorf("%w: pruned before until", history.ErrCursorExpired)
	for _, tc := range []struct {
		name  string
		req   Request
		err   error
		cause Cause
	}{
		{name: "non-cursor error maps to CauseRead", req: func() Request { r := request(); r.Follow = true; return r }(), err: dbErr, cause: CauseRead},
		{name: "cursor expiry detected before Until settles", req: followPastUntil(), err: expired, cause: CauseCursor},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &failingReader{Reader: memoryWith(t, 1), validateErr: tc.err}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err := New(r, &coverage{}).Run(ctx, tc.req, &sink{})
			assertCause(t, err, tc.cause, tc.err)
		})
	}
}

func TestVerifyCoverageIteratesChannelsInDeterministicSortedOrder(t *testing.T) {
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	channels := []string{"zeta", "beta", "alpha", "gamma"}
	starts := map[string]time.Time{"zeta": at, "beta": at, "alpha": at, "gamma": at}
	wantOrder := []string{"alpha", "beta", "gamma", "zeta"}
	for range 20 {
		m := memoryWith(t, 1)
		cov := &coverage{
			starts: starts,
			checkFn: func(ch []string) error {
				return fmt.Errorf("%w: gap in #%s", history.ErrIncomplete, ch[0])
			},
		}
		req := Request{Query: history.Query{Channels: channels}, Start: at.Add(time.Minute)}
		err := New(m, cov).Run(context.Background(), req, &sink{})
		if err == nil || err.Error() != fmt.Errorf("%w: gap in #alpha", history.ErrIncomplete).Error() {
			t.Fatalf("fail-fast error = %v, want deterministic #alpha gap", err)
		}
		if !slices.Equal(cov.checked, []string{"alpha"}) {
			t.Fatalf("checked = %v, want [alpha]", cov.checked)
		}

		covPartial := &coverage{
			starts: starts,
			checkFn: func(ch []string) error {
				return fmt.Errorf("%w: gap in #%s", history.ErrIncomplete, ch[0])
			},
		}
		req.Query.AllowPartial = true
		out := &sink{}
		if err := New(m, covPartial).Run(context.Background(), req, out); err != nil {
			t.Fatalf("partial Run failed: %v", err)
		}
		if !slices.Equal(covPartial.checked, wantOrder) {
			t.Fatalf("checked order = %v, want %v", covPartial.checked, wantOrder)
		}
		if len(out.warnings) != len(wantOrder) {
			t.Fatalf("warnings = %v, want %d", out.warnings, len(wantOrder))
		}
		for i, ch := range wantOrder {
			if want := fmt.Errorf("%w: gap in #%s", history.ErrIncomplete, ch).Error(); out.warnings[i].err.Error() != want {
				t.Fatalf("warning[%d] = %q, want %q", i, out.warnings[i].err.Error(), want)
			}
		}
	}
}

func TestVerifyCoverageChecksRecordedGapsAlongsideUnrecordedChannels(t *testing.T) {
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	missingErr := fmt.Errorf("%w: #unrecorded was never recorded", history.ErrIncomplete)
	gapErr := fmt.Errorf("%w: capture gap for #recorded (network)", history.ErrIncomplete)
	makeCov := func() *coverage {
		return &coverage{
			starts:    map[string]time.Time{"recorded": at},
			startsErr: missingErr,
			checkFn: func(ch []string) error {
				if ch[0] == "recorded" {
					return gapErr
				}
				return nil
			},
		}
	}

	req := Request{
		Query: history.Query{Channels: []string{"unrecorded", "recorded"}},
		Start: at.Add(time.Minute),
	}
	covStrict := makeCov()
	if err := New(memoryWith(t, 1), covStrict).Run(context.Background(), req, &sink{}); !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("strict Run = %v, want ErrIncomplete", err)
	}
	if len(covStrict.checked) != 0 {
		t.Fatalf("strict checked = %v, want none", covStrict.checked)
	}

	req.Query.AllowPartial = true
	covPartial := makeCov()
	out := &sink{}
	if err := New(memoryWith(t, 1), covPartial).Run(context.Background(), req, out); err != nil {
		t.Fatalf("partial Run failed: %v", err)
	}
	if !slices.Equal(covPartial.checked, []string{"recorded"}) {
		t.Fatalf("partial checked = %v, want [recorded]", covPartial.checked)
	}
	if len(out.warnings) != 2 {
		t.Fatalf("warnings = %v, want 2 warnings", out.warnings)
	}
	if out.warnings[0].cause != CauseIncomplete || out.warnings[0].err.Error() != missingErr.Error() {
		t.Fatalf("warning[0] = %+v, want %v", out.warnings[0], missingErr)
	}
	if out.warnings[1].cause != CauseIncomplete || out.warnings[1].err.Error() != gapErr.Error() {
		t.Fatalf("warning[1] = %+v, want %v", out.warnings[1], gapErr)
	}
}

func TestReplayerRunGuardsNilDependenciesAndDefaultsClock(t *testing.T) {
	m := memoryWith(t, 1)
	cov := &coverage{}
	out := &sink{}
	cases := []struct {
		name      string
		replayer  *Replayer
		sink      Sink
		wantCause Cause
	}{
		{"nil receiver", nil, out, CauseRead},
		{"nil reader", &Replayer{cov: cov}, out, CauseRead},
		{"nil coverage", &Replayer{r: m}, out, CauseRead},
		{"nil sink", New(m, cov), nil, CauseDeliver},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.replayer.Run(context.Background(), request(), tc.sink)
			failure, ok := errors.AsType[*Error](err)
			if !ok || failure.Cause != tc.wantCause {
				t.Fatalf("Run = %#v, want *replay.Error with cause %v", err, tc.wantCause)
			}
		})
	}
	zeroClock := &Replayer{r: m, cov: cov}
	delivered := &sink{}
	if err := zeroClock.Run(context.Background(), request(), delivered); err != nil {
		t.Fatalf("Run with nil now = %v, want nil", err)
	}
	if !slices.Equal(delivered.delivered, []int64{1}) {
		t.Fatalf("delivered = %v, want [1]", delivered.delivered)
	}
}

type cancelAfterSink struct {
	sink
	cancelAt int64
	cancel   context.CancelFunc
	deliverE error
	failAt   int64
}

func (s *cancelAfterSink) Deliver(ctx context.Context, r history.StoredRecord) (bool, error) {
	if s.failAt > 0 && r.Seq == s.failAt {
		return false, s.deliverE
	}
	stop, err := s.sink.Deliver(ctx, r)
	if s.cancelAt > 0 && r.Seq == s.cancelAt && s.cancel != nil {
		s.cancel()
	}
	return stop, err
}

type ctxCheckingReader struct {
	history.Reader
	reads int
}

func (r *ctxCheckingReader) ReadThrough(ctx context.Context, q history.Query, after, high int64, limit int) ([]history.StoredRecord, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, after, err
	}
	r.reads++
	return r.Reader.ReadThrough(ctx, q, after, high, limit)
}

func TestFollowFinishChecksContextBetweenPages(t *testing.T) {
	m := &ctxCheckingReader{Reader: memoryWith(t, pageSize+5)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelAfterSink{cancelAt: pageSize, cancel: cancel}
	req := request()
	req.Follow = true
	req.Query.Until = req.Start.Add(time.Hour)
	s := &session{Replayer: New(m, &coverage{}), req: req, sink: out, q: req.Query}
	if err := s.finish(ctx); err != nil {
		t.Fatalf("finish() after mid-drain cancel = %v, want nil", err)
	}
	if m.reads != 1 || len(out.delivered) != pageSize {
		t.Fatalf("reads=%d delivered=%d, want 1 page (%d records)", m.reads, len(out.delivered), pageSize)
	}
	if s.position != pageSize {
		t.Fatalf("position = %d, want %d", s.position, pageSize)
	}
}

func TestFollowPollAdvancesPositionOnlyAfterEmitSucceeds(t *testing.T) {
	m := memoryWith(t, 3)
	deliverErr := errors.New("broken pipe")
	out := &cancelAfterSink{failAt: 2, deliverE: deliverErr}
	req := request()
	req.Follow = true
	s := &session{Replayer: New(m, &coverage{}), req: req, sink: out, q: req.Query, lastOutput: time.Now()}
	done, err := s.poll(context.Background())
	if !done {
		t.Fatal("poll() done = false on deliver error, want true")
	}
	assertCause(t, err, CauseDeliver, deliverErr)
	if s.position != 0 {
		t.Fatalf("position advanced to %d despite failed emit, want 0", s.position)
	}

	okSink := &sink{}
	s.sink = okSink
	done, err = s.poll(context.Background())
	if done || err != nil {
		t.Fatalf("poll() = (%v, %v), want (false, nil)", done, err)
	}
	if s.position != 3 || !slices.Equal(okSink.delivered, []int64{1, 2, 3}) {
		t.Fatalf("position=%d delivered=%v, want 3 and [1 2 3]", s.position, okSink.delivered)
	}
}
