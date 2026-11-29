package livechat

import (
	"context"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// stalledStore returns a replay page that never advances the scan position.
// It honours cancellation, so a source that spins on it can still be closed.
// The embedded nil Reader panics on any method the source must not call.
type stalledStore struct{ history.Reader }

func (stalledStore) TailBoundary(context.Context, history.Query) (history.TailSelection, error) {
	return history.TailSelection{HighWater: 10}, nil
}

func (stalledStore) ReadThrough(ctx context.Context, _ history.Query, after, _ int64, _ int) ([]history.StoredRecord, int64, error) {
	return nil, after, ctx.Err()
}

func (stalledStore) ReadAfter(ctx context.Context, _ history.Query, after int64, _ int) ([]history.StoredRecord, int64, error) {
	return nil, after, ctx.Err()
}

func (stalledStore) Refresh(_ context.Context, record history.StoredRecord, _ bool) (history.StoredRecord, bool, error) {
	return record, true, nil
}

func (stalledStore) Healthy(context.Context, []string, time.Time) error { return nil }

func (stalledStore) Close() error { return nil }

// TestHistorySourceFailsWhenReplayMakesNoProgress: FEAT-017 asked for a guard
// on the replay loop. A feed whose page does not move past after would spin
// the source's goroutine forever; it must fail the source instead.
func TestHistorySourceFailsWhenReplayMakesNoProgress(t *testing.T) {
	t.Parallel()
	open := func() (HistoryStore, error) { return stalledStore{}, nil }
	source, err := NewHistorySource(context.Background(), open, []string{"alpha"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	select {
	case state := <-source.ConnectionStates():
		if state.Status != ConnectionFailed || state.Err == nil {
			t.Fatalf("state = %+v, want a failed state with its cause", state)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replay spun on a page that did not advance")
	}
}
