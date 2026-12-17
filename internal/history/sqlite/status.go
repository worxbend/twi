package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// statusListLimit caps the captures and gaps Status lists; the truncated
// flags report whether the store holds more.
const statusListLimit = 1024

// Status reports the store's identity, size, file privacy, schema, policy
// and up to statusListLimit captures and gaps, read in one read-only
// transaction.
func (s *Store) Status(ctx context.Context) (history.StoreStatus, error) {
	db, err := requireOpen(s)
	if err != nil {
		return history.StoreStatus{}, err
	}
	out := history.StoreStatus{UUID: s.uuid, Path: s.path, PrivateFiles: privateFilesOK(s.path)}
	if out.Bytes, err = storeBytes(s.path); err != nil {
		return out, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&out.DatabaseSchema); err != nil {
		return out, err
	}
	if out.RetentionAge, out.MaxBytes, err = policy(ctx, tx); err != nil {
		return out, err
	}
	if out.LowWater, out.HighWater, err = waterMarks(ctx, tx); err != nil {
		return out, err
	}
	if out.Captures, out.CapturesTruncated, err = listCaptures(ctx, tx, statusListLimit, storeNow(s)); err != nil {
		return out, err
	}
	out.Gaps, out.GapsTruncated, err = listGaps(ctx, tx, statusListLimit)
	return out, err
}

// privateFilesOK reports whether the store directory and every store file
// keep their private modes.
func privateFilesOK(path string) bool {
	private := validateDirectory(filepath.Dir(path)) == nil
	for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
		if history.CheckFile(path+suffix, suffix == "") != nil {
			private = false
		}
	}
	return private
}

// policy reads the stored retention age, formatted as a duration, and the
// byte budget.
func policy(ctx context.Context, q sqlQuerier) (string, int64, error) {
	var age, maxBytes int64
	if err := q.QueryRowContext(ctx, "SELECT retention_age,max_bytes FROM store_policy WHERE singleton=1").Scan(&age, &maxBytes); err != nil {
		return "", maxBytes, err
	}
	return time.Duration(age).String(), maxBytes, nil
}

// listCaptures returns up to limit capture intervals, newest first, and
// whether more exist. Health is judged at now.
func listCaptures(ctx context.Context, q sqlQuerier, limit int, now time.Time) ([]history.Capture, bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT channel,session,transport,started,ended,heartbeat,clean FROM capture_intervals ORDER BY started DESC LIMIT ?", limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var captures []history.Capture
	for rows.Next() {
		var c history.Capture
		var start, heartbeat int64
		var end sql.NullInt64
		if err = rows.Scan(&c.Channel, &c.Session, &c.Transport, &start, &end, &heartbeat, &c.Clean); err != nil {
			return captures, false, err
		}
		c.Started = fromNanos(start)
		c.Heartbeat = fromNanos(heartbeat)
		if end.Valid {
			c.Ended = new(fromNanos(end.Int64))
		}
		c.Healthy = c.Ended == nil && now.Sub(c.Heartbeat) <= history.HeartbeatFreshness
		captures = append(captures, c)
	}
	if err = rows.Err(); err != nil {
		return captures, false, err
	}
	if len(captures) > limit {
		return captures[:limit], true, nil
	}
	return captures, false, nil
}

// listGaps returns up to limit capture gaps, newest first, and whether more
// exist.
func listGaps(ctx context.Context, q sqlQuerier, limit int) ([]history.Gap, bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT channel,started,ended,cause,lost FROM capture_gaps ORDER BY started DESC LIMIT ?", limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var gaps []history.Gap
	for rows.Next() {
		var g history.Gap
		var start, end int64
		var lost sql.NullInt64
		if err = rows.Scan(&g.Channel, &start, &end, &g.Cause, &lost); err != nil {
			return gaps, false, err
		}
		g.Start = fromNanos(start)
		g.End = fromNanos(end)
		if lost.Valid {
			g.Lost = new(lost.Int64)
		}
		gaps = append(gaps, g)
	}
	if err = rows.Err(); err != nil {
		return gaps, false, err
	}
	if len(gaps) > limit {
		return gaps[:limit], true, nil
	}
	return gaps, false, nil
}
