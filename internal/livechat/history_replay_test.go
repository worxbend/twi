package livechat

import (
	"context"
	"testing"
	"time"
)

// stalledFeed returns a replay page that never advances the scan position.
// It honours cancellation, so a source that spins on it can still be closed.
type stalledFeed struct{}

func (stalledFeed) ReadThrough(ctx context.Context, after, _ int64, _ int) ([]HistoryRecord, int64, error) {
	return nil, after, ctx.Err()
}

func (stalledFeed) ReadAfter(ctx context.Context, after int64, _ int) ([]HistoryRecord, int64, error) {
	return nil, after, ctx.Err()
}

func (stalledFeed) Refresh(_ context.Context, record HistoryRecord) (HistoryRecord, bool, error) {
	return record, true, nil
}

func (stalledFeed) Captures(context.Context) ([]HistoryCapture, error) { return nil, nil }

func (stalledFeed) Close() error { return nil }

// TestHistorySourceFailsWhenReplayMakesNoProgress: FEAT-017 asked for a guard
// on the replay loop. A feed whose page does not move past after would spin
// the source's goroutine forever; it must fail the source instead.
func TestHistorySourceFailsWhenReplayMakesNoProgress(t *testing.T) {
	t.Parallel()
	open := func(context.Context, []string, int) (HistoryFeed, int64, error) { return stalledFeed{}, 10, nil }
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
