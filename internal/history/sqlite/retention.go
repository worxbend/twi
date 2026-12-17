package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/bits"
	"os"

	"github.com/worxbend/twi/internal/history"
)

func (s *Store) Prune(ctx context.Context, r history.Retention, dry bool) (history.PruneReport, error) {
	out := history.PruneReport{DryRun: dry}
	if s == nil {
		return out, errStoreClosed
	}
	var db *sql.DB
	if dry {
		var e error
		if db, e = requireOpen(s); e != nil {
			return out, e
		}
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		if e := requireWriter(s); e != nil {
			return out, e
		}
		db = s.db
	}
	if r.Age <= 0 || r.MaxBytes <= 0 {
		return out, errors.New("retention age and byte budget must be positive")
	}
	if r.Now.IsZero() {
		r.Now = storeNow(s)
	}
	bytes, e := storeBytes(s.path)
	if e != nil {
		return out, e
	}
	out.Bytes = bytes
	if out.Through, out.Records, e = planPrune(ctx, db, r, bytes); e != nil || dry {
		return out, e
	}
	if e = applyRetention(ctx, db, r, out.Through); e != nil {
		return out, e
	}
	return reclaimSpace(ctx, s, r.MaxBytes, out)
}

// planPrune finds the newest sequence to remove and the event count through
// it: events received before the cutoff, extended past the oldest events when
// the store exceeds its byte budget. It only reads.
func planPrune(ctx context.Context, db *sql.DB, r history.Retention, bytes int64) (int64, int64, error) {
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return 0, 0, e
	}
	defer tx.Rollback()
	var through, records int64
	if e = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM events WHERE received_at<?", r.Cutoff()).Scan(&through); e != nil {
		return through, records, e
	}
	if bytes > r.MaxBytes {
		var n, seq int64
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&n); e != nil {
			return through, records, e
		}
		if remove := pruneRemoveCount(n, bytes, r.MaxBytes); remove > 0 {
			if e = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM (SELECT seq FROM events ORDER BY seq LIMIT ?)", remove).Scan(&seq); e != nil {
				return through, records, e
			}
			if seq > through {
				through = seq
			}
		}
	}
	e = tx.QueryRowContext(ctx, "SELECT count(*) FROM events WHERE seq<=?", through).Scan(&records)
	return through, records, e
}

// pruneRemoveCount computes the oldest row count to prune to bring bytes under
// maxBytes without int64 overflow, clamped to [1, n] when n > 0.
func pruneRemoveCount(n, bytes, maxBytes int64) int64 {
	if n <= 0 || bytes <= 0 || maxBytes <= 0 || bytes <= maxBytes {
		return 0
	}
	hi, lo := bits.Mul64(uint64(n), uint64(bytes-maxBytes))
	q, _ := bits.Div64(hi, lo, uint64(bytes))
	if q >= uint64(n) {
		return n
	}
	remove := int64(q) + 1
	if remove < 1 {
		return 1
	}
	if remove > n {
		return n
	}
	return remove
}

// applyRetention persists the policy, retires expired capture and deletion
// metadata, and deletes events through the plan in one transaction.
func applyRetention(ctx context.Context, db *sql.DB, r history.Retention, through int64) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return storageError(e)
	}
	defer tx.Rollback()
	if e = setPolicy(ctx, tx, r); e != nil {
		return storageError(e)
	}
	cutoff := r.Cutoff()
	// Persist compact channel watermarks before retiring detailed deletion identities.
	if _, e = tx.ExecContext(ctx, `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at) SELECT channel,'','',? FROM tombstones WHERE deleted_at<? GROUP BY channel ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`, cutoff, cutoff); e != nil {
		return storageError(e)
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM tombstones WHERE deleted_at<?", cutoff); e != nil {
		return storageError(e)
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM capture_intervals WHERE ended<?", cutoff); e != nil {
		return storageError(e)
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM capture_gaps WHERE ended<?", cutoff); e != nil {
		return storageError(e)
	}
	if e = pruneRows(ctx, tx, through); e != nil {
		return storageError(e)
	}
	return storageError(tx.Commit())
}

func setPolicy(ctx context.Context, tx *sql.Tx, r history.Retention) error {
	_, e := tx.ExecContext(ctx, "UPDATE store_policy SET retention_age=?,max_bytes=? WHERE singleton=1", int64(r.Age), r.MaxBytes)
	return e
}

// reclaimSpace checkpoints and vacuums until the files fit the byte budget,
// deleting the oldest 1024 events per pass while they do not. It is a
// function, not a method, to keep Store within its method budget.
func reclaimSpace(ctx context.Context, s *Store, maxBytes int64, out history.PruneReport) (history.PruneReport, error) {
	// Bounded maintenance headroom includes the configured 4 MiB WAL allowance.
	for range history.ReclaimPassLimit {
		if _, e := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE); PRAGMA incremental_vacuum(1024); PRAGMA wal_checkpoint(TRUNCATE)"); e != nil {
			return out, storageError(e)
		}
		bytes, e := storeBytes(s.path)
		if e != nil {
			return out, e
		}
		out.Bytes = bytes
		if bytes-maxBytes <= history.MaintenanceReserveBytes {
			return out, nil
		}
		var high, count int64
		if e = s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0),COUNT(*) FROM (SELECT seq FROM events ORDER BY seq LIMIT ?)", history.ReclaimPageRows).Scan(&high, &count); e != nil {
			return out, storageError(e)
		}
		if count == 0 {
			return out, fmt.Errorf("%w: history budget below required metadata size or checkpoint blocked", history.ErrStorageFull)
		}
		if e = pruneThroughTx(ctx, s.db, high); e != nil {
			return out, e
		}
		out.Records += count
		out.Through = high
	}
	return out, fmt.Errorf("%w: retention maintenance exhausted bounded work; retry prune or increase budget", history.ErrStorageFull)
}

func pruneThroughTx(ctx context.Context, db *sql.DB, through int64) error {
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return storageError(e)
	}
	defer tx.Rollback()
	if e = pruneRows(ctx, tx, through); e != nil {
		return storageError(e)
	}
	return storageError(tx.Commit())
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
func storeBytes(path string) (int64, error) {
	var bytes int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		i, e := os.Stat(path + suffix)
		if e == nil {
			bytes += i.Size()
		} else if !errors.Is(e, os.ErrNotExist) {
			return 0, e
		}
	}
	return bytes, nil
}
