package sqlite

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// TestPruneDryRunPlanIsPinnedAndReadOnly pins the dry-run plan for a fixed
// store (T-072, DATA-014): the age and byte-budget branches give the same
// report on every run, and planning never changes the store.
func TestPruneDryRunPlanIsPinnedAndReadOnly(t *testing.T) {
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		maxBytes int64
		records  int64
		through  int64
	}{
		{"age cutoff", 1 << 30, 1, 1},
		{"byte budget", 1, 3, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			for i, id := range []string{"1", "2", "3"} {
				if _, _, err := s.Append(ctx, message("alpha", id, at.Add(time.Duration(i-2)*time.Hour))); err != nil {
					t.Fatal(err)
				}
			}
			retention := history.Retention{Age: 90 * time.Minute, MaxBytes: tt.maxBytes, Now: at}
			first, err := s.Prune(ctx, retention, true)
			if err != nil || first.Records != tt.records || first.Through != tt.through || !first.DryRun || first.Bytes <= 0 {
				t.Fatalf("dry run = %+v, %v; want records %d through %d", first, err, tt.records, tt.through)
			}
			second, err := s.Prune(ctx, retention, true)
			if err != nil || second != first {
				t.Fatalf("repeated dry run = %+v, %v; want %+v", second, err, first)
			}
			high, err := s.HighWater(ctx)
			if err != nil || high != 3 {
				t.Fatalf("high water = %d, %v", high, err)
			}
			if rows, _, err := s.ReadAfter(ctx, history.Query{Channels: []string{"alpha"}, AllowPartial: true}, 0, 10); err != nil || len(rows) != 3 {
				t.Fatalf("dry run deleted rows: %d, %v", len(rows), err)
			}
		})
	}
}

func TestPruneRemoveCountOverflowAndBounds(t *testing.T) {
	cases := []struct {
		name               string
		n, bytes, maxBytes int64
		want               int64
	}{
		{"zero rows", 0, 4096, 1, 0},
		{"negative rows", -5, 4096, 1, 0},
		{"under budget", 10, 100, 100, 0},
		{"typical", 3, 4096, 1, 3},
		{"max int64 overflow safe", math.MaxInt64, math.MaxInt64, 1, math.MaxInt64},
		{"large excess clamps to n", 1_000_000_000, math.MaxInt64, 1, 1_000_000_000},
		{"small excess removes at least one", 1, math.MaxInt64, math.MaxInt64 - 1, 1},
		{"half over budget", 1_000_000_000_000, 1 << 60, 1 << 59, 500_000_000_001},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := pruneRemoveCount(tc.n, tc.bytes, tc.maxBytes); got != tc.want {
				t.Fatalf("pruneRemoveCount(%d, %d, %d) = %d, want %d", tc.n, tc.bytes, tc.maxBytes, got, tc.want)
			}
		})
	}
}

func TestPlanPruneEmptyStoreExceedingBudget(t *testing.T) {
	s := fixture(t)
	through, records, err := planPrune(context.Background(), s.db, history.Retention{Age: time.Hour, MaxBytes: 1, Now: time.Now().UTC()}, 1<<20)
	if err != nil || through != 0 || records != 0 {
		t.Fatalf("planPrune on empty store = through %d, records %d, err %v; want 0, 0, nil", through, records, err)
	}
}
