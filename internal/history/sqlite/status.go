package sqlite

import (
	"context"
	"database/sql"
	"github.com/worxbend/twi/internal/history"
	"path/filepath"
	"time"
)

// statusListLimit caps the captures and gaps Status lists; the truncated
// flags report whether the store holds more.
const statusListLimit = 1024

func (s *Store) Status(ctx context.Context) (history.StoreStatus, error) {
	db, e := requireOpen(s)
	if e != nil {
		return history.StoreStatus{}, e
	}
	out := history.StoreStatus{UUID: s.uuid, Path: s.path, PrivateFiles: privateFilesOK(s.path)}
	if out.Bytes, e = storeBytes(s.path); e != nil {
		return out, e
	}
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&out.DatabaseSchema); e != nil {
		return out, e
	}
	if out.RetentionAge, out.MaxBytes, e = policy(ctx, tx); e != nil {
		return out, e
	}
	if out.LowWater, out.HighWater, e = waterMarks(ctx, tx); e != nil {
		return out, e
	}
	if out.Captures, out.CapturesTruncated, e = listCaptures(ctx, tx, statusListLimit, storeNow(s)); e != nil {
		return out, e
	}
	out.Gaps, out.GapsTruncated, e = listGaps(ctx, tx, statusListLimit)
	return out, e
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
	if e := q.QueryRowContext(ctx, "SELECT retention_age,max_bytes FROM store_policy WHERE singleton=1").Scan(&age, &maxBytes); e != nil {
		return "", maxBytes, e
	}
	return time.Duration(age).String(), maxBytes, nil
}

// listCaptures returns up to limit capture intervals, newest first, and
// whether more exist. Health is judged at now.
func listCaptures(ctx context.Context, q sqlQuerier, limit int, now time.Time) ([]history.Capture, bool, error) {
	rows, e := q.QueryContext(ctx, "SELECT channel,session,transport,started,ended,heartbeat,clean FROM capture_intervals ORDER BY started DESC LIMIT ?", limit+1)
	if e != nil {
		return nil, false, e
	}
	defer rows.Close()
	var captures []history.Capture
	for rows.Next() {
		var c history.Capture
		var start, heartbeat int64
		var end sql.NullInt64
		if e = rows.Scan(&c.Channel, &c.Session, &c.Transport, &start, &end, &heartbeat, &c.Clean); e != nil {
			return captures, false, e
		}
		c.Started = fromNanos(start)
		c.Heartbeat = fromNanos(heartbeat)
		if end.Valid {
			t := fromNanos(end.Int64)
			c.Ended = &t
		}
		c.Healthy = c.Ended == nil && now.Sub(c.Heartbeat) <= history.HeartbeatFreshness
		captures = append(captures, c)
	}
	if e = rows.Err(); e != nil {
		return captures, false, e
	}
	if len(captures) > limit {
		return captures[:limit], true, nil
	}
	return captures, false, nil
}

// listGaps returns up to limit capture gaps, newest first, and whether more
// exist.
func listGaps(ctx context.Context, q sqlQuerier, limit int) ([]history.Gap, bool, error) {
	rows, e := q.QueryContext(ctx, "SELECT channel,started,ended,cause,lost FROM capture_gaps ORDER BY started DESC LIMIT ?", limit+1)
	if e != nil {
		return nil, false, e
	}
	defer rows.Close()
	var gaps []history.Gap
	for rows.Next() {
		var g history.Gap
		var start, end int64
		var lost sql.NullInt64
		if e = rows.Scan(&g.Channel, &start, &end, &g.Cause, &lost); e != nil {
			return gaps, false, e
		}
		g.Start = fromNanos(start)
		g.End = fromNanos(end)
		if lost.Valid {
			n := lost.Int64
			g.Lost = &n
		}
		gaps = append(gaps, g)
	}
	if e = rows.Err(); e != nil {
		return gaps, false, e
	}
	if len(gaps) > limit {
		return gaps[:limit], true, nil
	}
	return gaps, false, nil
}
