// Package history stores observed chat and capture coverage in private SQLite state.
package history

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
	"modernc.org/sqlite"
)

var ErrStorageFull = errors.New("storage_full")
var ErrIncomplete = errors.New("history_incomplete")
var ErrCursorExpired = errors.New("cursor_expired")
var ErrWriterBusy = errors.New("history writer already active")

type Store struct {
	db         *sql.DB
	path, uuid string
	lock       *os.File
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
		e := unlockWriter(s.lock)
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

// AppendResult describes one input record after its entire batch commits.
type AppendResult struct {
	Record   automation.Record
	Inserted bool
}

func (s *Store) Append(ctx context.Context, r automation.Record) (automation.Record, bool, error) {
	results, err := s.AppendBatch(ctx, []automation.Record{r})
	if err != nil {
		return r, false, err
	}
	return results[0].Record, results[0].Inserted, nil
}

// AppendBatch atomically commits at most 100 observed records, in input order.
// Moderation in a batch affects earlier records and prevents later resurrection.
func (s *Store) AppendBatch(ctx context.Context, records []automation.Record) ([]AppendResult, error) {
	if s.lock == nil {
		return nil, errors.New("history opened read-only")
	}
	if len(records) == 0 || len(records) > 100 {
		return nil, errors.New("history batch requires 1 to 100 records")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := reserveDisk(s.path); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	results := make([]AppendResult, 0, len(records))
	hasModeration := false
	facts := batchFacts{}
	for _, record := range records {
		if record.Type != "message" {
			hasModeration = true
		}
		r, inserted, err := s.appendRecord(ctx, tx, facts, record)
		if err != nil {
			return nil, storageError(err)
		}
		facts.observe(r)
		results = append(results, AppendResult{r, inserted})
	}
	if hasModeration {
		for i := range results {
			if !results[i].Inserted {
				continue
			}
			seq := results[i].Record.Sequence
			var payload []byte
			if err := tx.QueryRowContext(ctx, "SELECT payload FROM events WHERE seq=?", seq).Scan(&payload); err != nil {
				return nil, storageError(err)
			}
			if err := json.Unmarshal(payload, &results[i].Record); err != nil {
				return nil, err
			}
			results[i].Record.Sequence = seq
			cursor := s.Cursor(seq)
			results[i].Record.Cursor = &cursor
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, storageError(err)
	}
	return results, nil
}

func (s *Store) appendRecord(ctx context.Context, tx *sql.Tx, facts batchFacts, r automation.Record) (automation.Record, bool, error) {
	if r.Type == "send_result" || r.Source == "local" {
		return r, false, errors.New("only observed records may enter history")
	}
	r.SchemaVersion = 1
	channel, err := twitch.ParseChannel(r.Channel.Login)
	if err != nil {
		return r, false, err
	}
	r.Channel.Login = channel.String()
	if r.ReceivedAt.IsZero() {
		r.ReceivedAt = time.Now().UTC()
	}
	if r.EventAt.IsZero() {
		r.EventAt = r.ReceivedAt
		r.TimeSource = "received"
	}
	r.Source = "history"
	r.Cursor = nil
	var e error
	if r.Type == "message" || r.Type == "user_notice" {
		var n int
		e = tx.QueryRowContext(ctx, "SELECT count(*) FROM tombstones WHERE channel=? AND message_id=?", r.Channel.Login, r.ID).Scan(&n)
		if e != nil {
			return r, false, e
		}
		r.Deleted = n > 0
		if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM moderation_boundaries WHERE channel=? AND before_at>=? AND (user_id='' AND user_login='' OR user_id=? AND user_id<>'' OR user_login=? AND user_login<>'')", r.Channel.Login, r.EventAt.UnixNano(), r.Author.ID, r.Author.Login).Scan(&n); e != nil {
			return r, false, e
		}
		r.Deleted = r.Deleted || n > 0
		if r.Type == "user_notice" && !r.Deleted {
			if r.Deleted, e = noticeErased(ctx, tx, r); e != nil {
				return r, false, e
			}
		}
		if r.Reply != nil {
			hidden, e := replyParentHidden(ctx, tx, facts, r.Channel.Login, r.Reply.ParentID)
			if e != nil {
				return r, false, e
			}
			if hidden {
				r.Reply.Text = ""
			}
		}
		if r.Deleted {
			redact(&r)
		}
	}
	if r.Type == "delete" || r.Type == "clear" || r.Type == "message_deleted" || r.Type == "chat_cleared" || r.Type == "user_banned" || r.Type == "user_timed_out" || r.Type == "user_messages_cleared" {
		if e = s.moderate(ctx, tx, r); e != nil {
			return r, false, e
		}
	}
	payload, e := json.Marshal(r)
	if len(payload) > 1024*1024 {
		return r, false, errors.New("normalized history record exceeds 1 MiB")
	}
	if e != nil {
		return r, false, e
	}
	res, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO events(channel,channel_id,kind,message_id,delivery_id,event_at,received_at,deleted,payload,author_id,author_login,reply_parent_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", r.Channel.Login, r.Channel.ID, r.Type, r.ID, r.DeliveryID, r.EventAt.UnixNano(), r.ReceivedAt.UnixNano(), r.Deleted, payload, r.Author.ID, r.Author.Login, replyParentID(r))
	if e != nil {
		return r, false, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return r, false, e
	}
	if n == 0 {
		return r, false, nil
	}
	r.Sequence, e = res.LastInsertId()
	if e != nil {
		return r, false, e
	}
	c := s.Cursor(r.Sequence)
	r.Cursor = &c
	return r, true, nil
}
func redact(r *automation.Record) {
	r.Text = ""
	r.Fragments = nil
	r.SystemText = ""
	r.NoticeParameters = nil
	if r.Reply != nil {
		r.Reply.Text = ""
	}
}

func storageError(err error) error {
	var databaseError *sqlite.Error
	if errors.As(err, &databaseError) && databaseError.Code()&255 == 13 {
		return fmt.Errorf("%w: SQLite write exhausted capacity", ErrStorageFull)
	}
	return err
}
