package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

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
		_, err := reclaimSpace(ctx, s, 1, history.PruneReport{})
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
		if _, err := reclaimSpace(cancelled, s, 1, history.PruneReport{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("reclaimSpace = %v, want context.Canceled", err)
		}
		if err := pruneThroughTx(cancelled, s.db, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("pruneThroughTx = %v, want context.Canceled", err)
		}
	})
	t.Run("oldest pages go until the files fit", func(t *testing.T) {
		out, err := reclaimSpace(ctx, s, 1, history.PruneReport{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Records == 0 || out.Records%history.ReclaimPageRows != 0 || out.Through != out.Records ||
			out.Through >= int64(seeded) || out.Bytes-1 > history.MaintenanceReserveBytes {
			t.Fatalf("report = %+v, want whole pages of the oldest of %d events and files within the reserve", out, seeded)
		}
		assertPrunedThrough(t, s, out.Through, seeded, at)
	})
	t.Run("a reader pinning the WAL leaves nothing to delete", func(t *testing.T) {
		assertReclaimBlockedByReader(t, s)
	})
}

// assertReclaimBlockedByReader deletes every event while a reader holds a
// snapshot from before, so no checkpoint can shrink the files: the reclaim
// finds no event left and reports the store full instead of looping.
func assertReclaimBlockedByReader(t *testing.T, s *Store) {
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
	defer snapshot.Rollback()
	// The writer's one connection gives up on the blocked checkpoints at
	// once instead of after the 3 s busy timeout.
	if _, err := s.db.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	var held int64
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&held); err != nil || held == 0 {
		t.Fatalf("reader snapshot holds %d events, %v", held, err)
	}
	if err := pruneThroughTx(ctx, s.db, 1<<62); err != nil {
		t.Fatal(err)
	}
	out, err := reclaimSpace(ctx, s, 1, history.PruneReport{})
	if !errors.Is(err, history.ErrStorageFull) || out.Records != 0 {
		t.Fatalf("reclaimSpace = %+v, %v; want no records and ErrStorageFull", out, err)
	}
}
