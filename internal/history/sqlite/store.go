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

var errStoreClosed = errors.New("history store is closed")

// requireOpen returns s's database handle or an error if s is nil or closed.
// It is a function, not a method, to keep Store within its method budget.
func requireOpen(s *Store) (*sql.DB, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.Lock()
	db := s.db
	s.mu.Unlock()
	if db == nil {
		return nil, errStoreClosed
	}
	return db, nil
}

// requireWriter refuses a write to a nil, closed, or read-only store.
// Caller must hold s.mu when s != nil.
// It is a function, not a method, to keep Store within its method budget.
func requireWriter(s *Store) error {
	if s == nil || s.db == nil {
		return errStoreClosed
	}
	if s.lock == nil {
		return history.ErrReadOnly
	}
	return nil
}

// execWrite serializes a single write statement under s.mu and maps SQLite
// capacity errors to history.ErrStorageFull.
func execWrite(ctx context.Context, s *Store, query string, args ...any) error {
	if s == nil {
		return errStoreClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := requireWriter(s); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, query, args...)
	return storageError(err)
}

func storeNow(s *Store) time.Time {
	if s == nil || s.now == nil {
		return wallClock()
	}
	return s.now()
}

// Close releases the database and the writer lock. No other method may be
// called after Close.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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
func (s *Store) UUID() string {
	if s == nil {
		return ""
	}
	return s.uuid
}
func (s *Store) Cursor(seq int64) string {
	return history.Position{Store: s.UUID(), Seq: seq}.String()
}
func (s *Store) ParseCursor(ctx context.Context, cursor string) (int64, error) {
	if s == nil {
		return 0, errStoreClosed
	}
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
	db, e := requireOpen(s)
	if e != nil {
		return e
	}
	low, high, e := waterMarks(ctx, db)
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
	db, e := requireOpen(s)
	if e != nil {
		return 0, e
	}
	return highWater(ctx, db)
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
