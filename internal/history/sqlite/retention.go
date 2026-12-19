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

// Prune applies r: it deletes events received before r's cutoff and, while
// the file exceeds r.MaxBytes, enough of the oldest events to fit, then
// reclaims space. A dry run only plans and reports, and works on a reader
// Store. A real prune needs a writer Store (history.ErrReadOnly otherwise)
// and holds the write mutex throughout.
func (s *Store) Prune(ctx context.Context, r history.Retention, dry bool) (history.PruneReport, error) {
	out := history.PruneReport{DryRun: dry}
	if s == nil {
		return out, errStoreClosed
	}
	var db *sql.DB
	if dry {
		var err error
		if db, err = requireOpen(s); err != nil {
			return out, err
		}
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := requireWriter(s); err != nil {
			return out, err
		}
		db = s.db
	}
	if r.Age <= 0 || r.MaxBytes <= 0 {
		return out, errors.New("retention age and byte budget must be positive")
	}
	if r.Now.IsZero() {
		r.Now = storeNow(s)
	}
	total, err := storeBytes(s.path)
	if err != nil {
		return out, err
	}
	bytes := total
	out.Bytes = total
	var busy bool
	if !dry && total > r.MaxBytes {
		if busy, err = checkpointWAL(ctx, db); err != nil {
			return out, err
		}
		if total, bytes, err = reclaimableBytes(ctx, s, busy); err != nil {
			return out, err
		}
		out.Bytes = total
	}
	if out.Through, out.Records, err = planPrune(ctx, db, r, bytes); err != nil || dry {
		return out, err
	}
	if err = applyRetention(ctx, db, r, out.Through); err != nil {
		return out, err
	}
	return reclaimSpace(ctx, s, r.MaxBytes, out, busy)
}

// pruneCutoffSQL is the newest sequence received before the cutoff, or 0. A
// plain MAX(seq) WHERE received_at<? has no usable index, so SQLite walks
// rowids backwards from the newest event, and an idle prune, which the
// recorder runs every few seconds under the write mutex, cost time linear in
// the store size. This form skips from channel to channel through the index
// on channel (a loose index scan) and reads each channel's expired range of
// event_channel_received, so an idle prune costs a few index seeks per
// channel. The unary + on seq turns off MAX's min/max optimization: with
// ANALYZE statistics, SQLite otherwise walks event_channel_seq backwards and
// reads every unexpired row of the channel.
const pruneCutoffSQL = "WITH RECURSIVE c(ch) AS (SELECT MIN(channel) FROM events UNION ALL SELECT (SELECT MIN(channel) FROM events WHERE channel>c.ch) FROM c WHERE c.ch IS NOT NULL) SELECT COALESCE(MAX((SELECT MAX(+seq) FROM events WHERE channel=c.ch AND received_at<?)),0) FROM c WHERE c.ch IS NOT NULL"

// planPrune finds the newest sequence to remove and the event count through
// it: events received before the cutoff, extended past the oldest events when
// the store exceeds its byte budget. It only reads.
func planPrune(ctx context.Context, db *sql.DB, r history.Retention, bytes int64) (int64, int64, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var through, records int64
	if err = tx.QueryRowContext(ctx, pruneCutoffSQL, r.Cutoff()).Scan(&through); err != nil {
		return through, records, err
	}
	if bytes > r.MaxBytes {
		var n, seq int64
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM events").Scan(&n); err != nil {
			return through, records, err
		}
		if remove := pruneRemoveCount(n, bytes, r.MaxBytes); remove > 0 {
			if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0) FROM (SELECT seq FROM events ORDER BY seq LIMIT ?)", remove).Scan(&seq); err != nil {
				return through, records, err
			}
			through = max(through, seq)
		}
	}
	err = tx.QueryRowContext(ctx, "SELECT count(*) FROM events WHERE seq<=?", through).Scan(&records)
	return through, records, err
}

// pruneRemoveCount computes the oldest row count to prune to bring bytes under
// maxBytes without int64 overflow. A store over budget with n > 0 rows gets a
// count in [1, n]: bytes-maxBytes < bytes keeps the quotient q below n, so
// q+1 neither drops under 1 nor passes n.
func pruneRemoveCount(n, bytes, maxBytes int64) int64 {
	if n <= 0 || bytes <= 0 || maxBytes <= 0 || bytes <= maxBytes {
		return 0
	}
	hi, lo := bits.Mul64(uint64(n), uint64(bytes-maxBytes))
	q, _ := bits.Div64(hi, lo, uint64(bytes))
	return int64(q) + 1
}

// applyRetention persists the policy, retires expired capture and deletion
// metadata, and deletes events through the plan in one transaction.
func applyRetention(ctx context.Context, db *sql.DB, r history.Retention, through int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(err)
	}
	defer tx.Rollback()
	if err = setPolicy(ctx, tx, r); err != nil {
		return storageError(err)
	}
	cutoff := r.Cutoff()
	// Persist compact channel watermarks before retiring detailed deletion identities.
	if _, err = tx.ExecContext(ctx, `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at) SELECT channel,'','',? FROM tombstones WHERE deleted_at<? GROUP BY channel ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`, cutoff, cutoff); err != nil {
		return storageError(err)
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tombstones WHERE deleted_at<?", cutoff); err != nil {
		return storageError(err)
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM capture_intervals WHERE ended<?", cutoff); err != nil {
		return storageError(err)
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM capture_gaps WHERE ended<?", cutoff); err != nil {
		return storageError(err)
	}
	if err = pruneRows(ctx, tx, through); err != nil {
		return storageError(err)
	}
	return storageError(tx.Commit())
}

func setPolicy(ctx context.Context, tx *sql.Tx, r history.Retention) error {
	_, err := tx.ExecContext(ctx, "UPDATE store_policy SET retention_age=?,max_bytes=? WHERE singleton=1", int64(r.Age), r.MaxBytes)
	return err
}

// reclaimSpace checkpoints and drains freelist pages until the files fit the
// byte budget, deleting the oldest ReclaimPageRows events per pass while they
// do not. When a reader blocks a WAL checkpoint (busy), reclaimSpace ignores
// WAL bytes it cannot checkpoint instead of over-deleting live rows or falsely
// failing. It is a function, not a method, to keep Store within its method
// budget.
func reclaimSpace(ctx context.Context, s *Store, maxBytes int64, out history.PruneReport, busy bool) (history.PruneReport, error) {
	// Bounded maintenance headroom includes the configured 4 MiB WAL allowance.
	for range history.ReclaimPassLimit {
		var err error
		if busy, err = checkpointAndVacuum(ctx, s.db, busy); err != nil {
			return out, err
		}
		total, effective, err := reclaimableBytes(ctx, s, busy)
		if err != nil {
			return out, err
		}
		out.Bytes = total
		if effective-maxBytes <= history.MaintenanceReserveBytes {
			return out, nil
		}
		var high, count int64
		if err = s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq),0),COUNT(*) FROM (SELECT seq FROM events ORDER BY seq LIMIT ?)", history.ReclaimPageRows).Scan(&high, &count); err != nil {
			return out, storageError(err)
		}
		if count == 0 {
			return out, fmt.Errorf("%w: history budget below required metadata size or checkpoint blocked", history.ErrStorageFull)
		}
		if err = pruneThroughTx(ctx, s.db, high); err != nil {
			return out, err
		}
		out.Records += count
		out.Through = high
	}
	return out, fmt.Errorf("%w: retention maintenance exhausted bounded work; retry prune or increase budget", history.ErrStorageFull)
}

// checkpointWAL runs a WAL checkpoint and truncates the WAL when no reader
// holds a snapshot. It probes with non-blocking PASSIVE first: when a reader
// pins an older WAL frame, PASSIVE returns checkpointed < logFrames immediately
// without sleeping for SQLite's busy_timeout.
func checkpointWAL(ctx context.Context, db *sql.DB) (busy bool, err error) {
	var busyFlag, logFrames, checkpointed int
	if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busyFlag, &logFrames, &checkpointed); err != nil {
		return false, storageError(err)
	}
	if busyFlag != 0 || checkpointed < logFrames {
		return true, nil
	}
	if err = db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busyFlag, &logFrames, &checkpointed); err != nil {
		return false, storageError(err)
	}
	return busyFlag != 0, nil
}

// checkpointAndVacuum checkpoints the WAL and drains freelist pages in bounded
// 1024-page chunks (4 MiB per pass) until no freelist pages remain or vacuuming
// stops making progress. Draining the whole freelist before measuring prevents
// over-deleting events or reporting a false ErrStorageFull on stores over 8 MiB.
// Once a reader blocks checkpointing (busy == true), subsequent chunks skip
// blocking TRUNCATE checkpoints so SQLite's busy_timeout is never multiplied
// per chunk.
func checkpointAndVacuum(ctx context.Context, db *sql.DB, busy bool) (bool, error) {
	var err error
	if !busy {
		if busy, err = checkpointWAL(ctx, db); err != nil {
			return false, err
		}
	}
	for {
		var before int64
		if err = db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&before); err != nil {
			return false, storageError(err)
		}
		if before == 0 {
			return busy, nil
		}
		if _, err = db.ExecContext(ctx, "PRAGMA incremental_vacuum(1024)"); err != nil {
			return false, storageError(err)
		}
		if !busy {
			if busy, err = checkpointWAL(ctx, db); err != nil {
				return false, err
			}
		}
		var after int64
		if err = db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&after); err != nil {
			return false, storageError(err)
		}
		if after >= before {
			return busy, nil
		}
	}
}

// reclaimableBytes returns the total bytes on disk and the byte size retention
// compares against maxBytes. When busy is true, the WAL could not be
// checkpointed, so un-checkpointable WAL bytes are excluded and the logical
// page size caps the comparison if incremental_vacuum already shrank the store
// in the WAL awaiting the next unblocked checkpoint.
func reclaimableBytes(ctx context.Context, s *Store, busy bool) (total, effective int64, err error) {
	total, wal, err := storeBytesSplit(s.path)
	if err != nil {
		return 0, 0, err
	}
	if !busy {
		return total, total, nil
	}
	effective = total - wal
	logical, err := logicalDBBytes(ctx, s.db)
	if err != nil {
		return 0, 0, err
	}
	if logical < effective {
		effective = logical
	}
	return total, effective, nil
}

func logicalDBBytes(ctx context.Context, db *sql.DB) (int64, error) {
	var pageCount, pageSize int64
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pageCount); err != nil {
		return 0, storageError(err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return 0, storageError(err)
	}
	return pageCount * pageSize, nil
}

func pruneThroughTx(ctx context.Context, db *sql.DB, through int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(err)
	}
	defer tx.Rollback()
	if err = pruneRows(ctx, tx, through); err != nil {
		return storageError(err)
	}
	return storageError(tx.Commit())
}
func pruneRows(ctx context.Context, tx *sql.Tx, through int64) error {
	if through == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO retention_state(channel,event_at,received_at) SELECT channel,MAX(event_at),MAX(received_at) FROM events WHERE seq<=? GROUP BY channel ON CONFLICT(channel) DO UPDATE SET event_at=MAX(event_at,excluded.event_at),received_at=MAX(received_at,excluded.received_at)`, through); err != nil {
		return err
	}
	// Old delayed records cannot resurrect content whose identity detail was retired.
	if _, err := tx.ExecContext(ctx, `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at) SELECT channel,'','',MAX(event_at) FROM events WHERE seq<=? GROUP BY channel ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`, through); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM events WHERE seq<=?", through); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE store_metadata SET low_water=MAX(low_water,?)", through)
	return err
}
func storeBytes(path string) (int64, error) {
	total, _, err := storeBytesSplit(path)
	return total, err
}

func storeBytesSplit(path string) (total, wal int64, err error) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		i, statErr := os.Stat(path + suffix)
		if statErr == nil {
			total += i.Size()
			if suffix == "-wal" {
				wal = i.Size()
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return 0, 0, statErr
		}
	}
	return total, wal, nil
}
