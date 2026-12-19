package replay

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/history"
)

// hidingReader hides the records in hidden when they are refreshed, as
// moderation that lands after a page was read does.
type hidingReader struct {
	history.Reader
	hidden []int64
}

func (r *hidingReader) Refresh(ctx context.Context, rec history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	current, visible, err := r.Reader.Refresh(ctx, rec, all)
	return current, visible && !slices.Contains(r.hidden, rec.Seq), err
}

// TestCheckpointsOncePerPage: a sink records the position once per page
// and once at the snapshot end, not once per record.
func TestCheckpointsOncePerPage(t *testing.T) {
	out := &sink{}
	if err := New(memoryWith(t, pageSize+44), &coverage{}).Run(context.Background(), request(), out); err != nil {
		t.Fatal(err)
	}
	if len(out.delivered) != pageSize+44 || !slices.Equal(out.checkpoints, []int64{pageSize, pageSize + 44, pageSize + 44}) {
		t.Fatalf("delivered %d checkpoints %v, want %d and the two page ends and the snapshot end", len(out.delivered), out.checkpoints, pageSize+44)
	}
}

// TestEndInsidePageCheckpointsHandledRecords: where a replay ends inside a
// page, its checkpoint covers every record handled before the end, hidden
// ones included, and no later one.
func TestEndInsidePageCheckpointsHandledRecords(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		out   *sink
		want  []int64
	}{
		{name: "every record", out: &sink{}, want: []int64{6, 6}},
		{name: "count", count: 2, out: &sink{}, want: []int64{4}},
		{name: "stop after hidden records", out: &sink{stopAt: 4}, want: []int64{3}},
		{name: "stop at the first record", out: &sink{stopAt: 1}, want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := request()
			req.Count = tc.count
			r := &hidingReader{Reader: memoryWith(t, 6), hidden: []int64{2, 3, 5}}
			if err := New(r, &coverage{}).Run(context.Background(), req, tc.out); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(tc.out.checkpoints, tc.want) {
				t.Fatalf("checkpoints %v, want %v", tc.out.checkpoints, tc.want)
			}
		})
	}
}

// TestCancellationInsidePageCheckpointsHandledRecords: a replay cancelled
// inside a page checkpoints the records it delivered before it saw the
// cancellation.
func TestCancellationInsidePageCheckpointsHandledRecords(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelAfterSink{cancelAt: 5, cancel: cancel}
	if err := New(memoryWith(t, 10), &coverage{}).Run(ctx, request(), out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.delivered, []int64{1, 2, 3, 4, 5}) || !slices.Equal(out.checkpoints, []int64{5}) {
		t.Fatalf("delivered %v checkpoints %v, want 1 to 5 and [5]", out.delivered, out.checkpoints)
	}
}

// cancelAtRefresh cancels ctx when Refresh is called for cancelAt and
// returns ctx.Err(), reproducing cancellation between the top-of-loop
// ctx.Err() check and Refresh.
type cancelAtRefresh struct {
	history.Reader
	cancelAt int64
	cancel   context.CancelFunc
}

func (r *cancelAtRefresh) Refresh(ctx context.Context, rec history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	if rec.Seq == r.cancelAt {
		r.cancel()
		return history.StoredRecord{}, false, ctx.Err()
	}
	return r.Reader.Refresh(ctx, rec, all)
}

// TestRefreshCancellationInsidePageCheckpointsHandledRecords: when ctx is
// cancelled in the window between the loop's check and Reader.Refresh,
// emit checkpoints the records already handled and stops cleanly instead
// of returning CauseRead.
func TestRefreshCancellationInsidePageCheckpointsHandledRecords(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &cancelAtRefresh{Reader: memoryWith(t, 10), cancelAt: 6, cancel: cancel}
	out := &sink{}
	if err := New(r, &coverage{}).Run(ctx, request(), out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.delivered, []int64{1, 2, 3, 4, 5}) || !slices.Equal(out.checkpoints, []int64{5}) {
		t.Fatalf("delivered %v checkpoints %v, want 1 to 5 and [5]", out.delivered, out.checkpoints)
	}
}

// TestCheckpointStopEndsReplay: a sink that stops at a checkpoint, as a
// closed pipe does when it writes held records out, ends the replay
// without error and without another page.
func TestCheckpointStopEndsReplay(t *testing.T) {
	out := &sink{checkpointStopAt: pageSize}
	if err := New(memoryWith(t, pageSize+10), &coverage{}).Run(context.Background(), request(), out); err != nil {
		t.Fatal(err)
	}
	if len(out.delivered) != pageSize || !slices.Equal(out.checkpoints, []int64{pageSize}) {
		t.Fatalf("delivered %d checkpoints %v, want one page and [%d]", len(out.delivered), out.checkpoints, pageSize)
	}
}

// TestCheckpointErrorCause: a checkpoint failure is CauseCheckpoint unless
// the sink names another cause, as it does for held records it could not
// write.
func TestCheckpointErrorCause(t *testing.T) {
	disk := errors.New("no space left on device")
	for _, tc := range []struct {
		name  string
		err   error
		cause Cause
	}{
		{name: "cursor file", err: disk, cause: CauseCheckpoint},
		{name: "held output", err: &Error{Cause: CauseDeliver, Err: disk}, cause: CauseDeliver},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := &sink{checkpointErr: tc.err}
			err := New(memoryWith(t, 3), &coverage{}).Run(context.Background(), request(), out)
			assertCause(t, err, tc.cause, disk)
		})
	}
}
