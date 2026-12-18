package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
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

// TestTailReadDoesNotScaleWithStoreSize pins RUN-2: a --last 10 tail of a
// channel reads about as many pages at 50k rows as at 5k. Before lowerBound,
// its first page walked the channel's index entries from seq 0 to the tail.
func TestTailReadDoesNotScaleWithStoreSize(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 50k rows")
	}
	if raceEnabled {
		t.Skip("seeds 50k rows, which race instrumentation makes slow")
	}
	t.Parallel()
	s := openPerfStore(t)
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(t, s, 0, perfSmallStore, at)
	atSmall := tailPages(t, s)
	seedPerfMessages(t, s, perfSmallStore, perfLargeStore, at)
	atLarge := tailPages(t, s)
	assertPagesDoNotScale(t, "--last 10 tail", atSmall, atLarge)
}

// tailPages reads perfChannel's last 10 messages as readHistory does, tail
// selection and pages, and returns the database pages that fetched.
func tailPages(t *testing.T, s *Store) int {
	t.Helper()
	q := history.Query{Channels: []string{perfChannel}, Last: 10, AllowPartial: true}
	var records []history.StoredRecord
	var err error
	pages := pageReads(t, s, func() { records, _, err = readHistory(context.Background(), s, q) })
	if err != nil || len(records) != q.Last {
		t.Fatalf("tail read %d records, %v; want %d", len(records), err, q.Last)
	}
	return pages
}

// TestLowerBoundKeepsTailPages checks lowerBound against the read it
// replaced, which started every page at after: page by page, tails over
// busy, quiet and moderated channels, and starts that leave a channel
// unbounded, return the same records and scan positions, with and without
// control events.
func TestLowerBoundKeepsTailPages(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	batch := make([]automation.Record, 60)
	for i := range batch {
		batch[i] = message(fmt.Sprintf("chan%d", i%3), fmt.Sprint(i), at.Add(time.Duration(i)*time.Millisecond))
	}
	appendRecords(t, s, batch)
	appendRecords(t, s, []automation.Record{{Type: "message_deleted", Channel: batch[54].Channel, TargetMessageID: "54", EventAt: at, ReceivedAt: at}})
	for _, q := range []history.Query{
		{Channels: []string{"chan0", "chan2"}, Last: 5},
		{Channels: []string{"chan1", "quiet"}, Last: 3},
		{Channels: []string{"chan0", "chan1"}, ChannelStarts: map[string]int64{"chan0": 40}},
	} {
		high, err := s.HighWater(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if q.Last > 0 {
			q.AllowPartial = true
			selection, err := s.TailBoundary(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			high, q.ChannelStarts, q.Last = selection.HighWater, selection.Starts, 0
		}
		for _, all := range []bool{false, true} {
			q.AllEvents = all
			assertPagesMatchUnbounded(t, s, q, high)
		}
	}
}

// assertPagesMatchUnbounded pages q through high, four records a page, and
// compares each page with the same query bound below by after alone.
func assertPagesMatchUnbounded(t *testing.T, s *Store, q history.Query, high int64) {
	t.Helper()
	ctx := context.Background()
	const limit = 4
	for after := int64(0); after < high; {
		got, scan, err := s.ReadThrough(ctx, q, after, high, limit)
		if err != nil {
			t.Fatal(err)
		}
		query, args := buildReadQuery(s.schema, q, "event_at", readPage{after: after, high: high, limit: limit})
		if args[0] != lowerBound(q, after) {
			t.Fatalf("first argument %v is not the lower bound", args[0])
		}
		args[0] = after
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		want, err := decodeEvents(rows, s.uuid, limit)
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		wantScan := max(after, high)
		if len(want) == limit {
			wantScan = want[limit-1].Seq
		}
		if !slices.Equal(seqs(got), seqs(want)) || scan != wantScan {
			t.Fatalf("channels %v from %v, all events %v, after %d: seqs %v scan %d, unbounded read has %v scan %d",
				q.Channels, q.ChannelStarts, q.AllEvents, after, seqs(got), scan, seqs(want), wantScan)
		}
		after = scan
	}
}

func seqs(records []history.StoredRecord) []int64 {
	out := make([]int64, len(records))
	for i, r := range records {
		out[i] = r.Seq
	}
	return out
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

type cancelOnCoverageQuerier struct {
	sqlQuerier
	cancel context.CancelFunc
}

func (q cancelOnCoverageQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if strings.Contains(query, "capture_intervals") {
		q.cancel()
		return nil, ctx.Err()
	}
	return q.sqlQuerier.QueryContext(ctx, query, args...)
}

func TestTailBoundaryAllowPartialReturnsContextAndDBErrors(t *testing.T) {
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)

	t.Run("canceled context before query", func(t *testing.T) {
		s := fixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		sel, err := s.TailBoundary(ctx, history.Query{Channels: []string{"alpha"}, Last: 1, AllowPartial: true})
		if !errors.Is(err, context.Canceled) || len(sel.Warnings) != 0 {
			t.Fatalf("TailBoundary = warnings %v, err %v; want context.Canceled with no warnings", sel.Warnings, err)
		}
	})

	t.Run("canceled context during coverage check", func(t *testing.T) {
		s := fixture(t)
		if _, _, err := s.Append(context.Background(), message("alpha", "m1", at)); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		out := history.TailSelection{Starts: map[string]int64{}, Received: map[string]time.Time{}, Counts: map[string]int64{}}
		p := tailParams{query: history.Query{Channels: []string{"alpha"}, Last: 1, AllowPartial: true}, high: 1, visible: visibleMessageSQL(s.schema), now: at}
		err := tailChannelBoundary(ctx, cancelOnCoverageQuerier{sqlQuerier: s.db, cancel: cancel}, "alpha", p, &out)
		if !errors.Is(err, context.Canceled) || len(out.Warnings) != 0 {
			t.Fatalf("tailChannelBoundary = warnings %v, err %v; want context.Canceled with no warnings", out.Warnings, err)
		}
	})

	t.Run("db error during coverage check", func(t *testing.T) {
		s := fixture(t)
		ctx := context.Background()
		if _, _, err := s.Append(ctx, message("alpha", "m1", at)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, "DROP TABLE capture_intervals"); err != nil {
			t.Fatal(err)
		}
		sel, err := s.TailBoundary(ctx, history.Query{Channels: []string{"alpha"}, Last: 1, AllowPartial: true})
		if err == nil || errors.Is(err, history.ErrIncomplete) || len(sel.Warnings) != 0 {
			t.Fatalf("TailBoundary = warnings %v, err %v; want DB error with no warnings", sel.Warnings, err)
		}
	})
}

func TestCheckCoverageZeroWidthWindowAndPointGaps(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at.Add(10 * time.Second) }

	if err := s.CheckCoverage(ctx, []string{"unrecorded"}, at, at); !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("unrecorded zero-width CheckCoverage = %v, want ErrIncomplete", err)
	}

	if err := s.BeginCapture(ctx, "alpha", "s-before", "irc", at.Add(-10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.EndCapture(ctx, "s-before", at.Add(-5*time.Second), true); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at, at); !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("uncovered instant CheckCoverage = %v, want ErrIncomplete", err)
	}

	if err := s.BeginCapture(ctx, "alpha", "s-cover", "irc", at.Add(-2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, "s-cover", at.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at.Add(-2 * time.Second), End: at, Cause: "ended-at-instant"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at, at); err != nil {
		t.Fatalf("covered zero-width CheckCoverage = %v, want nil", err)
	}

	if err := s.AddGap(ctx, history.Gap{Channel: "alpha", Start: at, End: at.Add(time.Nanosecond), Cause: "point-drop"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckCoverage(ctx, []string{"alpha"}, at, at); !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("point-gap zero-width CheckCoverage = %v, want ErrIncomplete", err)
	}
}

func TestCheckRetentionChecksAllChannelsWhenUnfiltered(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	for _, rec := range []struct {
		channel, id string
		ts          time.Time
	}{
		{"beta", "b-old", at.Add(-2 * time.Hour)},
		{"alpha", "a-old", at.Add(-2 * time.Hour)},
		{"alpha", "a-new", at},
	} {
		if _, _, err := s.Append(ctx, message(rec.channel, rec.id, rec.ts)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Prune(ctx, history.Retention{Age: time.Hour, MaxBytes: 1 << 30, Now: at}, false); err != nil {
		t.Fatal(err)
	}
	err := s.CheckRetention(ctx, history.Query{Since: at.Add(-3 * time.Hour), TimeField: history.TimeReceived})
	if !errors.Is(err, history.ErrIncomplete) || !strings.Contains(err.Error(), "#alpha") {
		t.Fatalf("unfiltered CheckRetention = %v, want ErrIncomplete for #alpha", err)
	}
	if err := s.CheckRetention(ctx, history.Query{Since: at.Add(-time.Minute), TimeField: history.TimeReceived}); err != nil {
		t.Fatalf("unfiltered CheckRetention after prune bound = %v, want nil", err)
	}
}

func TestCoverageStartsPopulatesValidChannelsAlongsideMissingErrors(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	if err := s.BeginCapture(ctx, "alpha", "s1", "irc", at); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginCapture(ctx, "gamma", "s2", "irc", at.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	starts, err := s.CoverageStarts(ctx, []string{"beta", "alpha", "delta", "gamma"}, 0)
	if !errors.Is(err, history.ErrIncomplete) {
		t.Fatalf("CoverageStarts err = %v, want ErrIncomplete", err)
	}
	msg := err.Error()
	betaIdx, deltaIdx := strings.Index(msg, "#beta"), strings.Index(msg, "#delta")
	if betaIdx < 0 || deltaIdx < 0 || betaIdx >= deltaIdx {
		t.Fatalf("CoverageStarts err = %q, want #beta before #delta", msg)
	}
	if len(starts) != 2 || !starts["alpha"].Equal(at) || !starts["gamma"].Equal(at.Add(10*time.Second)) {
		t.Fatalf("CoverageStarts map = %v, want alpha=%v and gamma=%v", starts, at, at.Add(10*time.Second))
	}
}
