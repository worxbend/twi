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
	// Only moderate changes rows stored earlier, so only a batch with a
	// moderation record must re-read what it inserted.
	needsRefresh := false
	facts := batchFacts{}
	for _, record := range records {
		if isModerationKind(kindOf(record)) {
			needsRefresh = true
		}
		r, inserted, err := s.appendRecord(ctx, tx, facts, record)
		if err != nil {
			return nil, storageError(err)
		}
		facts.observe(r)
		results = append(results, AppendResult{r, inserted})
	}
	if needsRefresh {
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
		if r, e = (moderationLookup{tx: tx, facts: facts}).redactModerated(ctx, r); e != nil {
			return r, false, e
		}
	}
	if isModerationKind(kindOf(r)) {
		if e = s.moderate(ctx, tx, r); e != nil {
			return r, false, e
		}
	}
	seq, inserted, e := insertEvent(ctx, tx, r)
	if e != nil || !inserted {
		return r, false, e
	}
	r.Sequence = seq
	c := s.Cursor(seq)
	r.Cursor = &c
	return r, true, nil
}

// Lookups that decide whether moderation stored earlier removed a record.
const (
	tombstonedSQL     = "SELECT count(*) FROM tombstones WHERE channel=? AND message_id=?"
	behindBoundarySQL = "SELECT count(*) FROM moderation_boundaries WHERE channel=? AND before_at>=? AND (user_id='' AND user_login='' OR user_id=? AND user_id<>'' OR user_login=? AND user_login<>'')"
)

// moderationLookup answers, inside one AppendBatch transaction, whether
// moderation stored earlier removed a record or the parent it replies to.
// A record observed after its moderation is born redacted.
type moderationLookup struct {
	tx    *sql.Tx
	facts batchFacts
}

// redactModerated returns r redacted when earlier moderation removed it, and
// with its reply preview blanked when that removed or may have removed the
// parent.
func (l moderationLookup) redactModerated(ctx context.Context, r automation.Record) (automation.Record, error) {
	erased, e := l.isErased(ctx, r)
	if e != nil {
		return r, e
	}
	r.Deleted = erased
	if r.Reply != nil {
		hidden, e := l.replyParentHidden(ctx, r.Channel.Login, r.Reply.ParentID)
		if e != nil {
			return r, e
		}
		if hidden {
			r.Reply.Text = ""
		}
	}
	if r.Deleted {
		redact(&r)
	}
	return r, nil
}

// isErased reports whether earlier moderation removed r: a deletion of its
// id, a channel or user boundary at or after its event time, or, for a user
// notice, a deleted legacy notice that erases it.
func (l moderationLookup) isErased(ctx context.Context, r automation.Record) (bool, error) {
	if tombstoned, e := l.isTombstoned(ctx, r); e != nil || tombstoned {
		return tombstoned, e
	}
	if behind, e := l.predatesBoundary(ctx, r); e != nil || behind {
		return behind, e
	}
	if kindOf(r) != kindUserNotice {
		return false, nil
	}
	return l.noticeErased(ctx, r)
}

// isTombstoned reports whether a message deletion already named r's id.
func (l moderationLookup) isTombstoned(ctx context.Context, r automation.Record) (bool, error) {
	var n int
	if e := l.tx.QueryRowContext(ctx, tombstonedSQL, r.Channel.Login, r.ID).Scan(&n); e != nil {
		return false, e
	}
	return n > 0, nil
}

// predatesBoundary reports whether a channel clear, or a ban, timeout or
// clear of r's author, happened at or after r's event time.
func (l moderationLookup) predatesBoundary(ctx context.Context, r automation.Record) (bool, error) {
	var n int
	if e := l.tx.QueryRowContext(ctx, behindBoundarySQL, r.Channel.Login, r.EventAt.UnixNano(), r.Author.ID, r.Author.Login).Scan(&n); e != nil {
		return false, e
	}
	return n > 0, nil
}

// maxPayloadBytes caps the stored JSON payload of one normalized record.
const maxPayloadBytes = 1 << 20

const insertEventSQL = "INSERT OR IGNORE INTO events(channel,channel_id,kind,message_id,delivery_id,event_at,received_at,deleted,payload,author_id,author_login,reply_parent_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)"

// insertEvent stores normalized record r and returns its sequence. inserted
// is false when INSERT OR IGNORE kept a row the store already holds.
func insertEvent(ctx context.Context, tx *sql.Tx, r automation.Record) (seq int64, inserted bool, err error) {
	payload, err := json.Marshal(r)
	if err != nil {
		return 0, false, err
	}
	if len(payload) > maxPayloadBytes {
		return 0, false, errors.New("normalized history record exceeds 1 MiB")
	}
	res, err := tx.ExecContext(ctx, insertEventSQL, r.Channel.Login, r.Channel.ID, r.Type, r.ID, r.DeliveryID, r.EventAt.UnixNano(), r.ReceivedAt.UnixNano(), r.Deleted, payload, r.Author.ID, r.Author.Login, replyParentID(r))
	if err != nil {
		return 0, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return 0, false, err
	}
	seq, err = res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	return seq, true, nil
}

func storageError(err error) error {
	var databaseError *sqlite.Error
	if errors.As(err, &databaseError) && databaseError.Code()&255 == 13 {
		return fmt.Errorf("%w: SQLite write exhausted capacity", ErrStorageFull)
	}
	return err
}
