package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
)

type Retention struct {
	Age      time.Duration
	MaxBytes int64
	Now      time.Time
}

// PruneReport is what Prune removed, or would remove when DryRun is set:
// Records events through sequence Through, leaving Bytes on disk.
// output.HistoryPruneV1 publishes it.
type PruneReport struct {
	Records int64
	Through int64
	Bytes   int64
	DryRun  bool
}

func (s *Store) Prune(ctx context.Context, r Retention, dry bool) (PruneReport, error) {
	out := PruneReport{DryRun: dry}
	if r.Age <= 0 || r.MaxBytes <= 0 {
		return out, errors.New("retention age and byte budget must be positive")
	}
	if r.Now.IsZero() {
		r.Now = s.now()
	}
	bytes, e := s.storeBytes()
	if e != nil {
		return out, e
	}
	out.Bytes = bytes
	if out.Through, out.Records, e = planPrune(ctx, s.db, r, bytes); e != nil || dry {
		return out, e
	}
	if e = requireWriter(s); e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = applyRetention(ctx, s.db, r, out.Through); e != nil {
		return out, e
	}
	return reclaimSpace(ctx, s, r.MaxBytes, out)
}

// cutoff is the receive time, in Unix nanoseconds, before which events expire.
func (r Retention) cutoff() int64 { return r.Now.Add(-r.Age).UnixNano() }

// planPrune finds the newest sequence to remove and the event count through
// it: events received before the cutoff, extended past the oldest events when
// the store exceeds its byte budget. It only reads.
func planPrune(ctx context.Context, db *sql.DB, r Retention, bytes int64) (int64, int64, error) {
	var through, records int64
	if e := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM events WHERE received_at<?", r.cutoff()).Scan(&through); e != nil {
		return through, records, e
	}
	if bytes > r.MaxBytes {
		var n, seq int64
		if e := db.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&n); e != nil {
			return through, records, e
		}
		remove := n*(bytes-r.MaxBytes)/bytes + 1
		if e := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM (SELECT seq FROM events ORDER BY seq LIMIT ?)", remove).Scan(&seq); e != nil {
			return through, records, e
		}
		if seq > through {
			through = seq
		}
	}
	e := db.QueryRowContext(ctx, "SELECT count(*) FROM events WHERE seq<=?", through).Scan(&records)
	return through, records, e
}

// applyRetention persists the policy, retires expired capture and deletion
// metadata, and deletes events through the plan in one transaction.
func applyRetention(ctx context.Context, db *sql.DB, r Retention, through int64) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = setPolicy(ctx, tx, r); e != nil {
		return e
	}
	cutoff := r.cutoff()
	// Persist compact channel watermarks before retiring detailed deletion identities.
	if _, e = tx.ExecContext(ctx, `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at) SELECT channel,'','',? FROM tombstones WHERE deleted_at<? GROUP BY channel ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`, cutoff, cutoff); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM tombstones WHERE deleted_at<?", cutoff); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM capture_intervals WHERE ended<?", cutoff); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM capture_gaps WHERE ended<?", cutoff); e != nil {
		return e
	}
	if e = pruneRows(ctx, tx, through); e != nil {
		return e
	}
	return tx.Commit()
}

func setPolicy(ctx context.Context, tx *sql.Tx, r Retention) error {
	_, e := tx.ExecContext(ctx, "UPDATE store_policy SET retention_age=?,max_bytes=? WHERE singleton=1", int64(r.Age), r.MaxBytes)
	return e
}

// reclaimSpace checkpoints and vacuums until the files fit the byte budget,
// deleting the oldest 1024 events per pass while they do not. It is a
// function, not a method, to keep Store within its method budget.
func reclaimSpace(ctx context.Context, s *Store, maxBytes int64, out PruneReport) (PruneReport, error) {
	// Bounded maintenance headroom includes the configured 4 MiB WAL allowance.
	for pass := 0; pass < reclaimPassLimit; pass++ {
		if _, e := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE); PRAGMA incremental_vacuum(1024); PRAGMA wal_checkpoint(TRUNCATE)"); e != nil {
			return out, e
		}
		bytes, e := s.storeBytes()
		if e != nil {
			return out, e
		}
		out.Bytes = bytes
		if bytes-maxBytes <= maintenanceReserveBytes {
			return out, nil
		}
		var high, count int64
		if e = s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0),COUNT(*) FROM (SELECT seq FROM events ORDER BY seq LIMIT ?)", reclaimPageRows).Scan(&high, &count); e != nil {
			return out, e
		}
		if count == 0 {
			return out, fmt.Errorf("%w: history budget below required metadata size or checkpoint blocked", ErrStorageFull)
		}
		tx, e := s.db.BeginTx(ctx, nil)
		if e != nil {
			return out, e
		}
		if e = pruneRows(ctx, tx, high); e != nil {
			tx.Rollback()
			return out, e
		}
		if e = tx.Commit(); e != nil {
			return out, e
		}
		out.Records += count
		out.Through = high
	}
	return out, fmt.Errorf("%w: retention maintenance exhausted bounded work; retry prune or increase budget", ErrStorageFull)
}
func pruneRows(ctx context.Context, tx *sql.Tx, through int64) error {
	if through == 0 {
		return nil
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO retention_state(channel,event_at,received_at) SELECT channel,MAX(event_at),MAX(received_at) FROM events WHERE seq<=? GROUP BY channel ON CONFLICT(channel) DO UPDATE SET event_at=MAX(event_at,excluded.event_at),received_at=MAX(received_at,excluded.received_at)`, through); e != nil {
		return e
	}
	// Old delayed records cannot resurrect content whose identity detail was retired.
	if _, e := tx.ExecContext(ctx, `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at) SELECT channel,'','',MAX(event_at) FROM events WHERE seq<=? GROUP BY channel ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`, through); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "DELETE FROM events WHERE seq<=?", through); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, "UPDATE store_metadata SET low_water=MAX(low_water,?)", through)
	return e
}
func (s *Store) storeBytes() (int64, error) {
	var bytes int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		i, e := os.Stat(s.path + suffix)
		if e == nil {
			bytes += i.Size()
		} else if !os.IsNotExist(e) {
			return 0, e
		}
	}
	return bytes, nil
}
