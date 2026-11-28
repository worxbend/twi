package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"modernc.org/sqlite"
)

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
		if kindOf(record) != kindMessage {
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
	r, e := normalizeObserved(r, time.Now().UTC())
	if e != nil {
		return r, false, e
	}
	if isRedactableKind(kindOf(r)) {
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
		if kindOf(r) == kindUserNotice && !r.Deleted {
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
	if isModerationKind(kindOf(r)) {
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
func storageError(err error) error {
	var databaseError *sqlite.Error
	if errors.As(err, &databaseError) && databaseError.Code()&255 == 13 {
		return fmt.Errorf("%w: SQLite write exhausted capacity", ErrStorageFull)
	}
	return err
}
