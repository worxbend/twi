package historytest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// Opener returns an empty store as its reader and writer sides, closed by
// the test's cleanup.
type Opener func(t *testing.T) (history.Reader, history.Writer)

// RunReaderContract checks the history.Reader behaviour replay and the TUI
// history source rely on. Each subtest opens a fresh store.
func RunReaderContract(t *testing.T, open Opener) {
	t.Run("EmptyStore", func(t *testing.T) { emptyStore(t, open) })
	t.Run("ReadAfterFiltersAndAdvancesScan", func(t *testing.T) { readAfterFilters(t, open) })
	t.Run("ReadThroughPages", func(t *testing.T) { readThroughPages(t, open) })
	t.Run("RecordsCarryCursors", func(t *testing.T) { recordsCarryCursors(t, open) })
	t.Run("TailBoundary", func(t *testing.T) { tailBoundary(t, open) })
	t.Run("ValidatePosition", func(t *testing.T) { validatePosition(t, open) })
}

// seed appends messages in order, one per channel login, and returns their
// sequences.
func seed(t *testing.T, w history.Writer, channels ...string) []int64 {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Millisecond)
	records := make([]automation.Record, len(channels))
	for i, channel := range channels {
		records[i] = automation.Record{Type: "message", ID: string(rune('a' + i)), Channel: automation.Channel{ID: channel, Login: channel},
			Author: automation.Author{ID: "viewer", Login: "viewer"}, Text: "body", EventAt: at, ReceivedAt: at, Transport: automation.TransportIRC}
	}
	results, err := w.AppendBatch(context.Background(), records)
	if err != nil {
		t.Fatal(err)
	}
	seqs := make([]int64, len(results))
	for i, result := range results {
		seqs[i] = result.Seq
	}
	return seqs
}

func emptyStore(t *testing.T, open Opener) {
	r, _ := open(t)
	ctx := context.Background()
	if high, err := r.HighWater(ctx); err != nil || high != 0 {
		t.Fatalf("HighWater = %d, %v; want 0", high, err)
	}
	if records, scan, err := r.ReadAfter(ctx, history.Query{}, 0, 10); err != nil || len(records) != 0 || scan != 0 {
		t.Fatalf("ReadAfter = %d records, scan %d, %v; want none at 0", len(records), scan, err)
	}
	if r.UUID() == "" {
		t.Fatal("UUID is empty")
	}
}

func readAfterFilters(t *testing.T, open Opener) {
	r, w := open(t)
	seqs := seed(t, w, "alpha", "beta", "alpha")
	records, scan, err := r.ReadAfter(context.Background(), history.Query{Channels: []string{"alpha"}}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].Seq != seqs[0] || records[1].Seq != seqs[2] {
		t.Fatalf("records = %+v, want alpha's %d and %d", records, seqs[0], seqs[2])
	}
	if scan != seqs[2] {
		t.Fatalf("scan = %d, want the high-water mark %d", scan, seqs[2])
	}
	if _, scan, err = r.ReadAfter(context.Background(), history.Query{Channels: []string{"gamma"}}, 0, 10); err != nil || scan != seqs[2] {
		t.Fatalf("scan over filtered rows = %d, %v; want %d", scan, err, seqs[2])
	}
}

func readThroughPages(t *testing.T, open Opener) {
	r, w := open(t)
	seqs := seed(t, w, "alpha", "alpha", "alpha")
	ctx := context.Background()
	page, scan, err := r.ReadThrough(ctx, history.Query{}, 0, seqs[2], 2)
	if err != nil || len(page) != 2 || scan != seqs[1] {
		t.Fatalf("first page = %d records, scan %d, %v; want 2 to %d", len(page), scan, err, seqs[1])
	}
	page, scan, err = r.ReadThrough(ctx, history.Query{}, scan, seqs[1], 2)
	if err != nil || len(page) != 0 || scan != seqs[1] {
		t.Fatalf("page past high = %d records, scan %d, %v; want none at %d", len(page), scan, err, seqs[1])
	}
	if _, _, err = r.ReadThrough(ctx, history.Query{}, 0, seqs[2], 0); err == nil {
		t.Fatal("ReadThrough accepted page size 0")
	}
}

func recordsCarryCursors(t *testing.T, open Opener) {
	r, w := open(t)
	seqs := seed(t, w, "alpha")
	ctx := context.Background()
	records, _, err := r.ReadAfter(ctx, history.Query{}, 0, 10)
	if err != nil || len(records) != 1 {
		t.Fatalf("ReadAfter = %+v, %v", records, err)
	}
	got := records[0]
	want := history.Position{Store: r.UUID(), Seq: seqs[0]}.String()
	if got.Record.Cursor == nil || *got.Record.Cursor != want || got.Record.Source != automation.SourceHistory {
		t.Fatalf("record = %+v, want history source and cursor %s", got.Record, want)
	}
	current, visible, err := r.Refresh(ctx, got, false)
	if err != nil || !visible || current.Seq != got.Seq {
		t.Fatalf("Refresh = %+v, %v, %v; want the visible record", current, visible, err)
	}
}

func tailBoundary(t *testing.T, open Opener) {
	r, w := open(t)
	seqs := seed(t, w, "alpha", "beta", "alpha", "alpha")
	q := history.Query{Channels: []string{"alpha", "beta"}, Last: 2, AllowPartial: true, TimeField: history.TimeReceived}
	selection, err := r.TailBoundary(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if selection.HighWater != seqs[3] || selection.Starts["alpha"] != seqs[2] || selection.Starts["beta"] != seqs[1] {
		t.Fatalf("selection = %+v, want high %d, alpha from %d, beta from %d", selection, seqs[3], seqs[2], seqs[1])
	}
	if selection.Counts["alpha"] != 2 || selection.Counts["beta"] != 1 {
		t.Fatalf("counts = %v, want alpha 2, beta 1", selection.Counts)
	}
	q.AllowPartial = false
	if _, err = r.TailBoundary(context.Background(), q); !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("short tail error = %v, want ErrIncomplete", err)
	}
}

func validatePosition(t *testing.T, open Opener) {
	r, w := open(t)
	seqs := seed(t, w, "alpha", "alpha")
	high := seqs[1]
	for seq, want := range map[int64]error{-1: history.ErrCursorExpired, 0: nil, high: nil, high + 1: history.ErrCursorExpired} {
		if err := r.ValidatePosition(context.Background(), seq); !errors.Is(err, want) {
			t.Errorf("ValidatePosition(%d) = %v, want %v", seq, err, want)
		}
	}
}
