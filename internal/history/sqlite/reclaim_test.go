package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// seedPastReserve appends perf messages until the checkpointed database
// exceeds maxBytes by more than history.MaintenanceReserveBytes, the most a
// prune leaves in place, and returns how many it appended. Seq i+1 holds
// index i. It measures after a checkpoint, as reclaimSpace does, because a
// WAL counted before one would vanish at the first pass.
func seedPastReserve(t *testing.T, s *Store, maxBytes int64, at time.Time) int {
	t.Helper()
	const step = 500
	for seeded := step; ; seeded += step {
		seedPerfMessages(t, s, seeded-step, seeded, at)
		if _, err := s.db.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		bytes, err := storeBytes(s.path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes-maxBytes > history.MaintenanceReserveBytes {
			return seeded
		}
	}
}

// pruneState is what a prune leaves for perfChannel: the events left, the
// first of them, the low-water mark, and the retention_state and channel-wide
// moderation_boundaries watermarks (0 when there is no row).
type pruneState struct {
	events, first, lowWater         int64
	retainedEventAt, retainedRecvAt int64
	moderationBefore                int64
}

func readPruneState(t *testing.T, s *Store) pruneState {
	t.Helper()
	var st pruneState
	err := s.db.QueryRowContext(context.Background(), `SELECT
		(SELECT count(*) FROM events), (SELECT COALESCE(MIN(seq),0) FROM events),
		(SELECT low_water FROM store_metadata),
		COALESCE((SELECT event_at FROM retention_state WHERE channel=?1),0),
		COALESCE((SELECT received_at FROM retention_state WHERE channel=?1),0),
		COALESCE((SELECT before_at FROM moderation_boundaries WHERE channel=?1 AND user_id='' AND user_login=''),0)`,
		perfChannel).Scan(&st.events, &st.first, &st.lowWater, &st.retainedEventAt, &st.retainedRecvAt, &st.moderationBefore)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// assertPrunedThrough requires that every event up to through is gone, that
// the newer ones remain, and that the watermarks moved to the newest event
// removed, perfMessage(through-1).
func assertPrunedThrough(t *testing.T, s *Store, through int64, seeded int, at time.Time) {
	t.Helper()
	newest := perfMessage(int(through)-1, at)
	want := pruneState{
		events: int64(seeded) - through, lowWater: through,
		retainedEventAt: newest.EventAt.UnixNano(), retainedRecvAt: newest.ReceivedAt.UnixNano(),
		moderationBefore: newest.EventAt.UnixNano(),
	}
	if want.events > 0 {
		want.first = through + 1
	}
	if got := readPruneState(t, s); got != want {
		t.Fatalf("after pruning through %d of %d: %+v, want %+v", through, seeded, got, want)
	}
}

// TestPruneToATinyBudget seeds just over the maintenance reserve and prunes
// with a one-byte budget: the plan takes every event, oldest first, the
// retention watermarks advance to the newest one, and the report counts what
// went.
func TestPruneToATinyBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds past the 4 MiB maintenance reserve")
	}
	if raceEnabled {
		t.Skip("seeds past the 4 MiB maintenance reserve, which race instrumentation makes slow")
	}
	t.Parallel()
	s := openPerfStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	seeded := seedPastReserve(t, s, 1, at)
	report, err := s.Prune(ctx, history.Retention{Age: history.DefaultRetentionAge, MaxBytes: 1, Now: at.Add(time.Hour)}, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.Records != int64(seeded) || report.Through != int64(seeded) || report.DryRun ||
		report.Bytes-1 > history.MaintenanceReserveBytes {
		t.Fatalf("report = %+v, want %d records through %d and files within the reserve", report, seeded, seeded)
	}
	assertPrunedThrough(t, s, report.Through, seeded, at)
}

// TestReclaimSpace drives the reclaim loop Prune ends with on a store still
// over its budget: it deletes the oldest ReclaimPageRows events a pass until
// the files fit, a failed pass changes nothing, and a reader pinning the WAL
// leaves nothing it can delete.
func TestReclaimSpace(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds past the 4 MiB maintenance reserve")
	}
	if raceEnabled {
		t.Skip("seeds past the 4 MiB maintenance reserve, which race instrumentation makes slow")
	}
	t.Parallel()
	s := openPerfStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	seeded := seedPastReserve(t, s, 1, at)

	t.Run("a failed pass rolls back", func(t *testing.T) {
		if _, err := s.db.ExecContext(ctx, "CREATE TRIGGER fail_prune BEFORE DELETE ON events BEGIN SELECT RAISE(ABORT,'injected prune failure'); END"); err != nil {
			t.Fatal(err)
		}
		_, err := reclaimSpace(ctx, s, 1, history.PruneReport{}, false)
		if err == nil || !strings.Contains(err.Error(), "injected prune failure") {
			t.Errorf("reclaimSpace = %v, want the injected failure", err)
		}
		if got, want := readPruneState(t, s), (pruneState{events: int64(seeded), first: 1}); got != want {
			t.Errorf("after a failed pass: %+v, want %+v", got, want)
		}
		if _, err := s.db.ExecContext(ctx, "DROP TRIGGER fail_prune"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a cancelled context deletes nothing", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := reclaimSpace(cancelled, s, 1, history.PruneReport{}, false); !errors.Is(err, context.Canceled) {
			t.Fatalf("reclaimSpace = %v, want context.Canceled", err)
		}
		if err := pruneThroughTx(cancelled, s.db, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("pruneThroughTx = %v, want context.Canceled", err)
		}
	})
	t.Run("oldest pages go until the files fit", func(t *testing.T) {
		out, err := reclaimSpace(ctx, s, 1, history.PruneReport{}, false)
		if err != nil {
			t.Fatal(err)
		}
		if out.Records == 0 || out.Records%history.ReclaimPageRows != 0 || out.Through != out.Records ||
			out.Through >= int64(seeded) || out.Bytes-1 > history.MaintenanceReserveBytes {
			t.Fatalf("report = %+v, want whole pages of the oldest of %d events and files within the reserve", out, seeded)
		}
		assertPrunedThrough(t, s, out.Through, seeded, at)
	})
	t.Run("a reader pinning the WAL ignores un-checkpointable WAL bytes", func(t *testing.T) {
		assertReclaimIgnoresPinnedWAL(t, s)
	})
}

func freelistCount(t *testing.T, s *Store) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRowContext(context.Background(), "PRAGMA freelist_count").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// assertReclaimIgnoresPinnedWAL holds a reader snapshot while the WAL grows
// past the maintenance reserve: reclaimSpace ignores the WAL bytes it cannot
// checkpoint instead of deleting live rows or returning a false ErrStorageFull,
// and a later reclaim checkpoints the WAL once the reader releases its snapshot.
func assertReclaimIgnoresPinnedWAL(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	reader, err := OpenContext(ctx, s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	snapshot, err := reader.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	// Keep the default 3 s busy_timeout so a blocked checkpoint would visibly
	// stall if reclaimSpace or Prune waited on it.
	var held int64
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&held); err != nil || held == 0 {
		t.Fatalf("reader snapshot holds %d events, %v", held, err)
	}
	// Grow the WAL past the maintenance reserve without growing the main DB
	// past it: deleting the older half writes WAL frames while live rows remain.
	before := readPruneState(t, s)
	if err := pruneThroughTx(ctx, s.db, before.first+before.events/2); err != nil {
		t.Fatal(err)
	}
	afterHalf := readPruneState(t, s)
	if afterHalf.events == 0 {
		t.Fatal("expected live events to remain while reader pins WAL")
	}
	if total, wal, err := storeBytesSplit(s.path); err != nil || wal == 0 || total-1 <= history.MaintenanceReserveBytes {
		t.Fatalf("pinned WAL setup total=%d wal=%d err=%v; want wal>0 and total > reserve", total, wal, err)
	}
	start := time.Now()
	out, err := reclaimSpace(ctx, s, 1, history.PruneReport{}, false)
	if err != nil || out.Records != 0 {
		t.Fatalf("reclaimSpace with pinned WAL = %+v, %v; want 0 extra deletes and nil error", out, err)
	}
	if got := readPruneState(t, s); got.events != afterHalf.events {
		t.Fatalf("live events = %d, want %d preserved while WAL is pinned", got.events, afterHalf.events)
	}
	// Prune must also ignore the un-checkpointable WAL during planning.
	rep, err := s.Prune(ctx, history.Retention{Age: history.DefaultRetentionAge, MaxBytes: history.MaintenanceReserveBytes, Now: time.Now().UTC()}, false)
	if err != nil || rep.Records != 0 {
		t.Fatalf("Prune with pinned WAL = %+v, %v; want 0 records and nil error", rep, err)
	}
	if elapsed := time.Since(start); elapsed >= 2*time.Second {
		t.Fatalf("pinned-WAL reclaimSpace+Prune took %v, want <2s (must not stall on busy_timeout)", elapsed)
	}
	if err := snapshot.Rollback(); err != nil {
		t.Fatal(err)
	}
	// Once the reader closes its snapshot, checkpointing truncates the WAL.
	if _, err := reclaimSpace(ctx, s, 1, history.PruneReport{}, false); err != nil {
		t.Fatalf("reclaimSpace after reader release = %v", err)
	}
	if _, wal, err := storeBytesSplit(s.path); err != nil || wal != 0 {
		t.Fatalf("wal bytes after reader release = %d, %v; want 0", wal, err)
	}
}

// TestPruneLargeStoreTinyBudgetDrainsFreelist guards against a store over
// 8 MiB returning a false ErrStorageFull when pruned to a tiny budget: one
// 1024-page incremental_vacuum frees only 4 MiB, so reclaimSpace must drain
// the remaining freelist pages before checking the budget.
func TestPruneLargeStoreTinyBudgetDrainsFreelist(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds past 8 MiB")
	}
	if raceEnabled {
		t.Skip("seeds past 8 MiB, which race instrumentation makes slow")
	}
	t.Parallel()
	s := openPerfStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	seeded := seedPastReserve(t, s, 5<<20, at) // > 9 MiB

	report, err := s.Prune(ctx, history.Retention{Age: history.DefaultRetentionAge, MaxBytes: 1, Now: at.Add(time.Hour)}, false)
	if err != nil {
		t.Fatalf("Prune on >8 MiB store = %v, want nil", err)
	}
	if report.Records != int64(seeded) || report.Through != int64(seeded) || report.Bytes-1 > history.MaintenanceReserveBytes {
		t.Fatalf("report = %+v, want %d records and files within reserve", report, seeded)
	}
	if free := freelistCount(t, s); free != 0 {
		t.Fatalf("freelist_count = %d, want 0", free)
	}
}

// TestPruneLargeStoreModerateBudgetDoesNotOverDelete guards against
// reclaimSpace over-deleting rows and leaving freelist pages when applyRetention
// already freed more than 1024 pages.
func TestPruneLargeStoreModerateBudgetDoesNotOverDelete(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds past 8 MiB")
	}
	if raceEnabled {
		t.Skip("seeds past 8 MiB, which race instrumentation makes slow")
	}
	t.Parallel()
	s := openPerfStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	seedPastReserve(t, s, 6<<20, at) // > 10 MiB

	retention := history.Retention{Age: history.DefaultRetentionAge, MaxBytes: 2 << 20, Now: at.Add(time.Hour)}
	dry, err := s.Prune(ctx, retention, true)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := s.Prune(ctx, retention, false)
	if err != nil {
		t.Fatal(err)
	}
	if actual.Records != dry.Records {
		t.Fatalf("pruned %d records, dry-run planned %d (over-deleted %d)", actual.Records, dry.Records, actual.Records-dry.Records)
	}
	if actual.Bytes-retention.MaxBytes > history.MaintenanceReserveBytes {
		t.Fatalf("bytes = %d, want <= %d + reserve", actual.Bytes, retention.MaxBytes)
	}
	if free := freelistCount(t, s); free != 0 {
		t.Fatalf("freelist_count = %d, want 0", free)
	}
}

func openPinnedSnapshot(t *testing.T, s *Store, wantEvents int64) *sql.Tx {
	t.Helper()
	ctx := context.Background()
	reader, err := OpenContext(ctx, s.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	snapshot, err := reader.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = snapshot.Rollback() })
	var held int64
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&held); err != nil || held != wantEvents {
		t.Fatalf("reader snapshot holds %d events, %v; want %d", held, err, wantEvents)
	}
	return snapshot
}

// seedLargePastReserve grows the store past maxBytes+MaintenanceReserveBytes
// using 4 KiB message payloads so >8 MiB (>2048 pages, multiple 1024-page
// vacuum chunks) needs ~2,300 rows rather than tens of thousands of tiny rows
// whose FTS5/index deletion can exceed wall-clock bounds under heavy parallel
// test load without hitting SQLite's busy_timeout.
func seedLargePastReserve(t *testing.T, s *Store, maxBytes int64, at time.Time) int {
	t.Helper()
	body := strings.Repeat("a", 4096)
	const step = 200
	for seeded := step; ; seeded += step {
		for start := seeded - step; start < seeded; start += perfBatch {
			batch := make([]automation.Record, 0, perfBatch)
			for i := start; i < min(start+perfBatch, seeded); i++ {
				r := perfMessage(i, at)
				r.Text = body
				batch = append(batch, r)
			}
			if _, err := s.AppendBatch(context.Background(), batch); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.db.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			t.Fatal(err)
		}
		bytes, err := storeBytes(s.path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes-maxBytes > history.MaintenanceReserveBytes {
			return seeded
		}
	}
}

// TestPruneUnderPinnedReaderDefaultBusyTimeout verifies that with the default
// 3 s SQLite busy_timeout, neither an idle prune nor a multi-chunk (>8 MiB)
// prune under a pinned reader multiplies the 3 s busy-timeout across chunks.
func TestPruneUnderPinnedReaderDefaultBusyTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds past 8 MiB")
	}
	if raceEnabled {
		t.Skip("seeds past 8 MiB, which race instrumentation makes slow")
	}
	s := openPerfStore(t)
	ctx := context.Background()
	var busyTimeout int
	if err := s.db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil || busyTimeout != 3000 {
		t.Fatalf("busy_timeout = %d, %v; want default 3000", busyTimeout, err)
	}
	at := time.Now().UTC().Add(-time.Hour)
	seeded := seedLargePastReserve(t, s, 5<<20, at) // > 9 MiB (>2048 pages => multiple 1024-page vacuum chunks)
	var pages int64
	if err := s.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil || pages <= 2048 {
		t.Fatalf("page_count = %d, %v; want >2048 for multi-chunk vacuum", pages, err)
	}
	snapshot := openPinnedSnapshot(t, s, int64(seeded))

	// Write one more event so the WAL is non-empty while the reader pins the
	// pre-write snapshot (typical of a live recorder with a concurrent query).
	seedPerfMessages(t, s, seeded, seeded+1, at)
	seeded++

	idleStart := time.Now()
	idleRep, err := s.Prune(ctx, history.Retention{Age: history.DefaultRetentionAge, MaxBytes: history.DefaultMaxBytes, Now: at.Add(time.Hour)}, false)
	if err != nil || idleRep.Records != 0 || time.Since(idleStart) >= 2*time.Second {
		t.Fatalf("idle Prune = %+v, %v in %v; want 0 records, nil error, <2s", idleRep, err, time.Since(idleStart))
	}

	pruneStart := time.Now()
	rep, err := s.Prune(ctx, history.Retention{Age: history.DefaultRetentionAge, MaxBytes: 1, Now: at.Add(time.Hour)}, false)
	if err != nil || time.Since(pruneStart) >= 2*time.Second {
		t.Fatalf("multi-chunk Prune = %v in %v; want nil error and <2s", err, time.Since(pruneStart))
	}
	if rep.Records != int64(seeded) || rep.Through != int64(seeded) || freelistCount(t, s) != 0 {
		t.Fatalf("report = %+v, freelist = %d; want %d records through %d and 0 freelist", rep, freelistCount(t, s), seeded, seeded)
	}

	if err := snapshot.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prune(ctx, history.Retention{Age: history.DefaultRetentionAge, MaxBytes: 1, Now: at.Add(time.Hour)}, false); err != nil {
		t.Fatalf("follow-up Prune after reader release = %v", err)
	}
	if _, wal, err := storeBytesSplit(s.path); err != nil || wal != 0 {
		t.Fatalf("wal bytes after reader release = %d, %v; want 0", wal, err)
	}
}
