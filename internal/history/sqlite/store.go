// Package sqlite stores observed chat and capture coverage in private SQLite
// state. Store implements the history Reader, CoverageReader and Writer ports.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/privatefs"
)

type Store struct {
	db         *sql.DB
	path, uuid string
	lock       *privatefs.FileLock
	mu         sync.Mutex
	schema     int
	now        func() time.Time  // wallClock outside tests
	appendSQL  *appendStatements // prepared for writers only
}

// requireWriter refuses a write to a store that does not hold the writer lock.
// It is a function, not a method, to keep Store within its method budget.
func requireWriter(s *Store) error {
	if s.lock == nil {
		return history.ErrReadOnly
	}
	return nil
}

// Close releases the database and the writer lock. No other method may be
// called after Close.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	stmtErr := s.appendSQL.close()
	s.appendSQL = nil
	var dbErr error
	if s.db != nil {
		dbErr = s.db.Close()
		s.db = nil
	}
	var lockErr error
	if s.lock != nil {
		lockErr = s.lock.Unlock()
		s.lock = nil
	}
	return errors.Join(stmtErr, dbErr, lockErr)
}
func (s *Store) UUID() string { return s.uuid }
func (s *Store) Cursor(seq int64) string {
	return history.Position{Store: s.uuid, Seq: seq}.String()
}
func (s *Store) ParseCursor(ctx context.Context, cursor string) (int64, error) {
	p, e := history.DecodeCursor(cursor, s.uuid)
	if e != nil {
		return 0, e
	}
	if e = s.ValidatePosition(ctx, p.Seq); e != nil {
		return 0, e
	}
	return p.Seq, nil
}

// ValidatePosition reports ErrCursorExpired unless the store still serves
// seq: not negative, after the newest pruned sequence, and not past the
// high-water mark.
func (s *Store) ValidatePosition(ctx context.Context, seq int64) error {
	if seq < 0 {
		return history.ErrCursorExpired
	}
	low, high, e := waterMarks(ctx, s.db)
	if e != nil {
		return e
	}
	if (low > 0 && seq <= low) || seq > high {
		return history.ErrCursorExpired
	}
	return nil
}

// sqlQuerier is the read subset shared by *sql.DB and *sql.Tx so query helpers
// can execute either standalone or inside a single read transaction without
// re-entering the one-connection pool.
type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) HighWater(ctx context.Context) (int64, error) {
	return highWater(ctx, s.db)
}

func highWater(ctx context.Context, q sqlQuerier) (int64, error) {
	var n int64
	e := q.QueryRowContext(ctx, "SELECT "+highWaterExpr).Scan(&n)
	return n, e
}

// wallClock is the default Store clock: the current time in UTC.
func wallClock() time.Time { return time.Now().UTC() }

// fromNanos is the UTC time of a stored Unix nanosecond timestamp.
func fromNanos(n int64) time.Time { return time.Unix(0, n).UTC() }

var (
	_ history.Reader         = (*Store)(nil)
	_ history.CoverageReader = (*Store)(nil)
	_ history.Writer         = (*Store)(nil)
)
