package history

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"
)

// statusListLimit caps the captures and gaps Status lists; the truncated
// flags report whether the store holds more.
const statusListLimit = 1024

type Capture struct {
	Channel   string     `json:"channel"`
	Session   string     `json:"session"`
	Transport string     `json:"transport"`
	Started   time.Time  `json:"started"`
	Ended     *time.Time `json:"ended"`
	Heartbeat time.Time  `json:"heartbeat"`
	Clean     bool       `json:"clean"`
	Healthy   bool       `json:"healthy"`
}
type Status struct {
	Type              string    `json:"type"`
	SchemaVersion     int       `json:"schema_version"`
	DatabaseSchema    int       `json:"database_schema"`
	Path              string    `json:"path"`
	PrivateFiles      bool      `json:"private_files"`
	Bytes             int64     `json:"bytes"`
	RetentionAge      string    `json:"retention_age"`
	MaxBytes          int64     `json:"max_bytes"`
	UUID              string    `json:"store_uuid"`
	HighWater         int64     `json:"high_water"`
	LowWater          int64     `json:"low_water"`
	CapturesTruncated bool      `json:"captures_truncated"`
	GapsTruncated     bool      `json:"gaps_truncated"`
	Captures          []Capture `json:"captures"`
	Gaps              []Gap     `json:"gaps"`
}

func (s *Store) Status(ctx context.Context) (Status, error) {
	out := Status{SchemaVersion: 1, Type: "history_status", UUID: s.uuid, Path: s.path, PrivateFiles: privateFilesOK(s.path)}
	if e := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&out.DatabaseSchema); e != nil {
		return out, e
	}
	var e error
	if out.RetentionAge, out.MaxBytes, e = policy(ctx, s.db); e != nil {
		return out, e
	}
	if out.Bytes, e = s.storeBytes(); e != nil {
		return out, e
	}
	e = s.db.QueryRowContext(ctx, "SELECT low_water,COALESCE((SELECT seq FROM sqlite_sequence WHERE name='events'),0) FROM store_metadata").Scan(&out.LowWater, &out.HighWater)
	if e != nil {
		return out, e
	}
	if out.Captures, out.CapturesTruncated, e = listCaptures(ctx, s.db, statusListLimit); e != nil {
		return out, e
	}
	out.Gaps, out.GapsTruncated, e = listGaps(ctx, s.db, statusListLimit)
	return out, e
}

// privateFilesOK reports whether the store directory and every store file
// keep their private modes.
func privateFilesOK(path string) bool {
	private := validateDirectory(filepath.Dir(path)) == nil
	for _, suffix := range []string{"", "-wal", "-shm", ".lock"} {
		if checkFile(path+suffix, suffix == "") != nil {
			private = false
		}
	}
	return private
}

// policy reads the stored retention age, formatted as a duration, and the
// byte budget.
func policy(ctx context.Context, db *sql.DB) (string, int64, error) {
	var age, maxBytes int64
	if e := db.QueryRowContext(ctx, "SELECT retention_age,max_bytes FROM store_policy WHERE singleton=1").Scan(&age, &maxBytes); e != nil {
		return "", maxBytes, e
	}
	return time.Duration(age).String(), maxBytes, nil
}

// listCaptures returns up to limit capture intervals, newest first, and
// whether more exist.
func listCaptures(ctx context.Context, db *sql.DB, limit int) ([]Capture, bool, error) {
	rows, e := db.QueryContext(ctx, "SELECT channel,session,transport,started,ended,heartbeat,clean FROM capture_intervals ORDER BY started DESC LIMIT ?", limit+1)
	if e != nil {
		return nil, false, e
	}
	defer rows.Close()
	var captures []Capture
	for rows.Next() {
		var c Capture
		var start, heartbeat int64
		var end sql.NullInt64
		if e = rows.Scan(&c.Channel, &c.Session, &c.Transport, &start, &end, &heartbeat, &c.Clean); e != nil {
			return captures, false, e
		}
		c.Started = time.Unix(0, start).UTC()
		c.Heartbeat = time.Unix(0, heartbeat).UTC()
		if end.Valid {
			t := time.Unix(0, end.Int64).UTC()
			c.Ended = &t
		}
		c.Healthy = c.Ended == nil && nowUTC().Sub(c.Heartbeat) <= 15*time.Second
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
func listGaps(ctx context.Context, db *sql.DB, limit int) ([]Gap, bool, error) {
	rows, e := db.QueryContext(ctx, "SELECT channel,started,ended,cause,lost FROM capture_gaps ORDER BY started DESC LIMIT ?", limit+1)
	if e != nil {
		return nil, false, e
	}
	defer rows.Close()
	var gaps []Gap
	for rows.Next() {
		var g Gap
		var start, end int64
		var lost sql.NullInt64
		if e = rows.Scan(&g.Channel, &start, &end, &g.Cause, &lost); e != nil {
			return gaps, false, e
		}
		g.Start = time.Unix(0, start).UTC()
		g.End = time.Unix(0, end).UTC()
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
