package sqlite

import (
	"context"
	"testing"
)

// TestStatusTruncatesListsAtLimit pins captures_truncated and gaps_truncated
// (T-072, DATA-015): Status lists at most 1024 rows of each and reports
// truncation only when a table holds more.
func TestStatusTruncatesListsAtLimit(t *testing.T) {
	const seed = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO capture_intervals(channel,session,transport,started,heartbeat) SELECT 'alpha','s'||i,'irc',i,i FROM n;
WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<?)
INSERT INTO capture_gaps(channel,started,ended,cause,lost) SELECT 'alpha',i,i+1,'overflow',NULL FROM n`
	tests := []struct {
		name      string
		rows      int
		listed    int
		truncated bool
	}{
		{"empty", 0, 0, false},
		{"at limit", 1024, 1024, false},
		{"over limit", 1025, 1024, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			if tt.rows > 0 {
				if _, err := s.db.ExecContext(ctx, seed, tt.rows, tt.rows); err != nil {
					t.Fatal(err)
				}
			}
			status, err := s.Status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(status.Captures) != tt.listed || status.CapturesTruncated != tt.truncated {
				t.Errorf("captures = %d truncated %t; want %d truncated %t", len(status.Captures), status.CapturesTruncated, tt.listed, tt.truncated)
			}
			if len(status.Gaps) != tt.listed || status.GapsTruncated != tt.truncated {
				t.Errorf("gaps = %d truncated %t; want %d truncated %t", len(status.Gaps), status.GapsTruncated, tt.listed, tt.truncated)
			}
			if tt.listed > 0 && (status.Captures[0].Session != "s1024" && status.Captures[0].Session != "s1025") {
				t.Errorf("captures not newest first: %q", status.Captures[0].Session)
			}
		})
	}
}
