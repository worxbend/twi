package livechat

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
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

// panickingStore fails the replay by panicking, the way a store bug would.
type panickingStore struct{ history.Reader }

func (panickingStore) TailBoundary(context.Context, history.Query) (history.TailSelection, error) {
	return history.TailSelection{HighWater: 10}, nil
}

func (panickingStore) ReadThrough(context.Context, history.Query, int64, int64, int) ([]history.StoredRecord, int64, error) {
	panic("history replay boom")
}

func (panickingStore) Healthy(context.Context, []string, time.Time) error { return nil }

func (panickingStore) Close() error { return nil }

func TestHistorySourcePanicBecomesConnectionFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(previous) })

		source, err := NewHistorySource(t.Context(), func() (HistoryStore, error) { return panickingStore{}, nil }, []string{"alpha"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()
		synctest.Wait()

		select {
		case state := <-source.ConnectionStates():
			if state.Status != ConnectionFailed || state.Detail != connectionInternalError || state.Err != nil {
				t.Fatalf("state = %+v, want failed %q without the panic value", state, connectionInternalError)
			}
		default:
			t.Fatal("panic in history replay did not report a connection failure")
		}
		if !strings.Contains(logs.String(), "history replay boom") {
			t.Fatalf("panic log = %q, want the recovered value", logs.String())
		}
	})
}

// TestHistorySourceFailsWhenReplayMakesNoProgress: FEAT-017 asked for a guard
// on the replay loop. A feed whose page does not move past after would spin
// the source's goroutine forever; it must fail the source instead.
func TestHistorySourceFailsWhenReplayMakesNoProgress(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		open := func() (HistoryStore, error) { return stalledStore{}, nil }
		source, err := NewHistorySource(t.Context(), open, []string{"alpha"}, 10)
		if err != nil {
			t.Fatal(err)
		}
		defer source.Close()
		synctest.Wait()

		select {
		case state := <-source.ConnectionStates():
			if state.Status != ConnectionFailed || state.Err == nil {
				t.Fatalf("state = %+v, want a failed state with its cause", state)
			}
		default:
			t.Fatal("replay spun on a page that did not advance")
		}
	})
}
