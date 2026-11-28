// Package history stores observed chat and capture coverage in private SQLite state.
package history

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
)

var ErrStorageFull = errors.New("storage_full")
var ErrIncomplete = errors.New("history_incomplete")
var ErrCursorExpired = errors.New("cursor_expired")
var ErrWriterBusy = errors.New("history writer already active")

type Store struct {
	db         *sql.DB
	path, uuid string
	lock       *privatefs.FileLock
	mu         sync.Mutex
	schema     int
}
type Query struct {
	Channels                []string
	Last                    int
	Since, Until            time.Time
	TimeField               string
	AllEvents, AllowPartial bool
	ChannelStarts           map[string]int64
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.db != nil {
		err = s.db.Close()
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
	return base64.RawURLEncoding.EncodeToString([]byte(s.uuid + ":" + strconv.FormatInt(seq, 10)))
}
func (s *Store) ParseCursor(ctx context.Context, cursor string) (int64, error) {
	b, e := base64.RawURLEncoding.DecodeString(cursor)
	if e != nil {
		return 0, ErrCursorExpired
	}
	p := strings.Split(string(b), ":")
	if len(p) != 2 || p[0] != s.uuid {
		return 0, ErrCursorExpired
	}
	seq, e := strconv.ParseInt(p[1], 10, 64)
	if e != nil || seq < 0 {
		return 0, ErrCursorExpired
	}
	var low, high int64
	if e = s.db.QueryRowContext(ctx, "SELECT low_water,COALESCE((SELECT seq FROM sqlite_sequence WHERE name='events'),0) FROM store_metadata").Scan(&low, &high); e != nil {
		return 0, e
	}
	if (low > 0 && seq <= low) || seq > high {
		return 0, ErrCursorExpired
	}
	return seq, nil
}
func (s *Store) HighWater(ctx context.Context) (int64, error) {
	var n int64
	e := s.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='events'),0)").Scan(&n)
	return n, e
}
