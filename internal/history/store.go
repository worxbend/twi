// Package history stores observed chat and capture coverage in private SQLite state.
package history

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
)

var ErrStorageFull = errors.New("storage_full")
var ErrIncomplete = errors.New("history_incomplete")
var ErrCursorExpired = errors.New("cursor_expired")
var ErrWriterBusy = errors.New("history writer already active")

// ErrReadOnly is the error of every write to a store opened without the
// writer lock (Open).
var ErrReadOnly = errors.New("history opened read-only")

type Store struct {
	db         *sql.DB
	path, uuid string
	lock       *privatefs.FileLock
	mu         sync.Mutex
	schema     int
	now        func() time.Time  // wallClock outside tests
	appendSQL  *appendStatements // prepared for writers only
}
type Query struct {
	Channels                []string
	Last                    int
	Since, Until            time.Time
	TimeField               TimeField
	AllEvents, AllowPartial bool
	ChannelStarts           map[string]int64
}

// requireWriter refuses a write to a store that does not hold the writer lock.
// It is a function, not a method, to keep Store within its method budget.
func requireWriter(s *Store) error {
	if s.lock == nil {
		return ErrReadOnly
	}
	return nil
}

// Close releases the database and the writer lock. No other method may be
// called after Close.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	err := s.appendSQL.close()
	s.appendSQL = nil
	if s.db != nil {
		if e := s.db.Close(); err == nil {
			err = e
		}
		s.db = nil
	}
	if s.lock != nil {
		e := s.lock.Unlock()
		s.lock = nil
		if err == nil {
			err = e
		}
	}
	return err
}
func (s *Store) UUID() string { return s.uuid }
func (s *Store) Cursor(seq int64) string {
	return Position{Store: s.uuid, Seq: seq}.String()
}
func (s *Store) ParseCursor(ctx context.Context, cursor string) (int64, error) {
	p, e := DecodeCursor(cursor, s.uuid)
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
		return ErrCursorExpired
	}
	low, high, e := waterMarks(ctx, s.db)
	if e != nil {
		return e
	}
	if (low > 0 && seq <= low) || seq > high {
		return ErrCursorExpired
	}
	return nil
}
func (s *Store) HighWater(ctx context.Context) (int64, error) {
	var n int64
	e := s.db.QueryRowContext(ctx, "SELECT "+highWaterExpr).Scan(&n)
	return n, e
}
