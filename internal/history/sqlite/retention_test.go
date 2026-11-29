package sqlite

import (
	"context"
	"github.com/worxbend/twi/internal/history"
	"testing"
	"time"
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
				if _, _, e := s.Append(ctx, message("alpha", id, at.Add(time.Duration(i-2)*time.Hour))); e != nil {
					t.Fatal(e)
				}
			}
			retention := history.Retention{Age: 90 * time.Minute, MaxBytes: tt.maxBytes, Now: at}
			first, e := s.Prune(ctx, retention, true)
			if e != nil || first.Records != tt.records || first.Through != tt.through || !first.DryRun || first.Bytes <= 0 {
				t.Fatalf("dry run = %+v, %v; want records %d through %d", first, e, tt.records, tt.through)
			}
			second, e := s.Prune(ctx, retention, true)
			if e != nil || second != first {
				t.Fatalf("repeated dry run = %+v, %v; want %+v", second, e, first)
			}
			high, e := s.HighWater(ctx)
			if e != nil || high != 3 {
				t.Fatalf("high water = %d, %v", high, e)
			}
			if rows, _, e := s.ReadAfter(ctx, history.Query{Channels: []string{"alpha"}, AllowPartial: true}, 0, 10); e != nil || len(rows) != 3 {
				t.Fatalf("dry run deleted rows: %d, %v", len(rows), e)
			}
		})
	}
}
