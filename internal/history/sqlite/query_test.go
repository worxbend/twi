package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/history"
)

func TestParseTimeField(t *testing.T) {
	cases := []struct {
		name    string
		want    history.TimeField
		wantErr bool
	}{
		{name: "event", want: history.TimeEvent},
		{name: "received", want: history.TimeReceived},
		{name: "", wantErr: true},
		{name: "Event", wantErr: true},
		{name: "bogus", wantErr: true},
	}
	for _, tc := range cases {
		got, err := history.ParseTimeField(tc.name)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ParseTimeField(%q) = %v, %v; want %v, error %v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

// invalidQueries are selections no store can answer (DATA-012). Each must
// fail validation, never reach SQLite or fall back to a default.
func invalidQueries(at time.Time) []struct {
	name, want string
	query      history.Query
} {
	return []struct {
		name, want string
		query      history.Query
	}{
		{"channel starts without channels", "channel starts require explicit channels", history.Query{ChannelStarts: map[string]int64{"alpha": 1}}},
		{"unknown time field", "invalid time field", history.Query{Channels: []string{"alpha"}, Since: at, TimeField: history.TimeReceived + 1}},
		{"negative last", "last must not be negative", history.Query{Channels: []string{"alpha"}, Last: -1}},
		{"until before since", "until must not be before since", history.Query{Channels: []string{"alpha"}, Since: at, Until: at.Add(-time.Second)}},
	}
}

func TestQueryValidateRejectsInvalidSelections(t *testing.T) {
	at := time.Now().UTC()
	for _, tc := range invalidQueries(at) {
		if err := tc.query.Validate(); err == nil || err.Error() != tc.want {
			t.Errorf("%s: Validate() = %v, want %q", tc.name, err, tc.want)
		}
	}
	valid := history.Query{Channels: []string{"alpha"}, Since: at, Until: at, ChannelStarts: map[string]int64{"alpha": 1}, TimeField: history.TimeReceived}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() = %v for a valid selection", err)
	}
}

func TestStoreEntryPointsValidateQueries(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	if _, _, err := s.Append(ctx, message("alpha", "m1", at)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range invalidQueries(at) {
		if _, _, err := s.ReadThrough(ctx, tc.query, 0, 1, 10); err == nil || err.Error() != tc.want {
			t.Errorf("ReadThrough %s: %v, want %q", tc.name, err, tc.want)
		}
		if err := s.CheckRetention(ctx, tc.query); err == nil || err.Error() != tc.want {
			t.Errorf("CheckRetention %s: %v, want %q", tc.name, err, tc.want)
		}
		if tc.query.Last != 0 || len(tc.query.Channels) == 0 {
			continue // TailBoundary's own check rejects these first
		}
		tail := tc.query
		tail.Last = 1
		if _, err := s.TailBoundary(ctx, tail); err == nil || err.Error() != tc.want {
			t.Errorf("TailBoundary %s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestTailBoundaryTransactionalOnWriter(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at.Add(5 * time.Second) }
	if err := s.BeginCapture(ctx, "alpha", "s1", "irc", at); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, "s1", at.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if _, _, err := s.Append(ctx, message("alpha", "m"+string(rune('0'+i)), at.Add(time.Duration(i)*time.Second))); err != nil {
			t.Fatal(err)
		}
	}
	sel, err := s.TailBoundary(ctx, history.Query{Channels: []string{"alpha"}, Last: 2})
	if err != nil {
		t.Fatalf("TailBoundary on writer failed: %v", err)
	}
	if sel.HighWater != 3 || sel.Starts["alpha"] != 2 || sel.Counts["alpha"] != 2 {
		t.Fatalf("unexpected tail selection: %+v", sel)
	}
	// Ensure the read-only transaction cleanly returned the writer connection for further writes.
	if _, _, err := s.Append(ctx, message("alpha", "m4", at.Add(4*time.Second))); err != nil {
		t.Fatalf("Append after TailBoundary failed: %v", err)
	}
}

func TestCoverageStartsSkipsEventScanOnResume(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	if err := s.BeginCapture(ctx, "alpha", "s1", "irc", at); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginCapture(ctx, "quiet", "s1", "irc", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Append(ctx, message("alpha", "m1", at.Add(10*time.Second))); err != nil {
		t.Fatal(err)
	}
	starts, err := s.CoverageStarts(ctx, []string{"alpha", "quiet"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := at.Add(10 * time.Second)
	for _, ch := range []string{"alpha", "quiet"} {
		if !starts[ch].Equal(want) {
			t.Fatalf("CoverageStarts[%s] = %v, want %v", ch, starts[ch], want)
		}
	}
}

func TestBuildReadQueryEmitsVisibilityFilterAtMostOnce(t *testing.T) {
	visible := visibleMessageSQL(pinnedSchemaVersion)
	cases := []struct {
		name      string
		allEvents bool
		last      int
		wantCount int
	}{
		{"all events without last", true, 0, 0},
		{"messages without last", false, 0, 1},
		{"all events with last", true, 5, 1},
		{"messages with last", false, 5, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := history.Query{Channels: []string{"alpha"}, AllEvents: tc.allEvents, Last: tc.last}
			sqlText, _ := buildReadQuery(pinnedSchemaVersion, q, "event_at", readPage{after: 0, high: 10, limit: 10})
			if got := strings.Count(sqlText, visible); got != tc.wantCount {
				t.Fatalf("visibility filter count = %d, want %d in SQL:\n%s", got, tc.wantCount, sqlText)
			}
		})
	}
}

func TestReadThroughClampsScanWhenAfterExceedsHigh(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	rows, scan, err := s.ReadThrough(ctx, history.Query{Channels: []string{"alpha"}}, 10, 5, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 || scan != 10 {
		t.Fatalf("ReadThrough(after=10, high=5) = %d rows, scan=%d; want 0 rows, scan=10", len(rows), scan)
	}
}

func TestReadOnlySnapshotsReleaseSingleConnection(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at.Add(10 * time.Second) }
	if err := s.BeginCapture(ctx, "alpha", "s1", "irc", at); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, "s1", at.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at.Add(3 * time.Second), End: at.Add(4 * time.Second), Cause: "network"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Status(ctx); err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	if _, err := s.CoverageStarts(ctx, []string{"alpha"}, 0); err != nil {
		t.Fatalf("CoverageStarts failed: %v", err)
	}
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at, at.Add(10*time.Second)); !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("CheckCoverage = %v, want ErrIncomplete for capture gap", err)
	}
	if _, _, err := s.Append(ctx, message("alpha", "after-snapshots", at.Add(11*time.Second))); err != nil {
		t.Fatalf("Append after read-only snapshot reads failed: %v", err)
	}
}
