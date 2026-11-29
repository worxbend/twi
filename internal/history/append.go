package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/automation"
	"modernc.org/sqlite"
)

// AppendResult describes one input record after its entire batch commits.
// Seq is 0 when the record was not inserted.
type AppendResult struct {
	StoredRecord
	Inserted bool
}

func (s *Store) Append(ctx context.Context, r automation.Record) (StoredRecord, bool, error) {
	results, err := s.AppendBatch(ctx, []automation.Record{r})
	if err != nil {
		return StoredRecord{Record: r}, false, err
	}
	return results[0].StoredRecord, results[0].Inserted, nil
}

// MaxBatch is the most records one AppendBatch commits.
const MaxBatch = 100

// AppendBatch atomically commits at most MaxBatch observed records, in input order.
// Moderation in a batch affects earlier records and prevents later resurrection.
func (s *Store) AppendBatch(ctx context.Context, records []automation.Record) ([]AppendResult, error) {
	if err := requireWriter(s); err != nil {
		return nil, err
	}
	if len(records) == 0 || len(records) > MaxBatch {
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
	lookup := moderationLookup{tx: tx, stmts: s.appendSQL.bind(ctx, tx)}
	results := make([]AppendResult, 0, len(records))
	moderation := batchModeration{}
	facts := batchFacts{}
	for i, record := range records {
		stored, inserted, err := s.appendRecord(ctx, lookup, facts, record)
		if err != nil {
			return nil, storageError(err)
		}
		moderation.observe(i, stored.Record)
		facts.observe(stored.Record)
		results = append(results, AppendResult{stored, inserted})
	}
	for i := range results {
		if !moderation.changed(i, results[i]) {
			continue
		}
		seq := results[i].Seq
		stored := storedEvent{seq: seq}
		if err := tx.QueryRowContext(ctx, "SELECT payload,deleted FROM events WHERE seq=?", seq).Scan(&stored.payload, &stored.deleted); err != nil {
			return nil, storageError(err)
		}
		if results[i].StoredRecord, err = stored.decode(s.uuid); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, storageError(err)
	}
	return results, nil
}

// batchModeration maps each channel to the batch index of its last
// moderation record.
type batchModeration map[string]int

// observe notes r, appended at batch index i, when it is moderation.
func (m batchModeration) observe(i int, r automation.Record) {
	if isModerationKind(kindOf(r)) {
		m[r.Channel.Login] = i
	}
}

// changed reports whether moderation later in the batch may have changed the
// row of result i after it was inserted. moderate only changes message and
// user notice rows of its own channel; a record appended after the channel's
// last moderation was already redacted by appendRecord's lookups.
func (m batchModeration) changed(i int, result AppendResult) bool {
	last, moderated := m[result.Record.Channel.Login]
	return result.Inserted && moderated && i < last && isRedactableKind(kindOf(result.Record))
}

// appendRecord normalizes, redacts and stores r through lookup, the batch's
// transaction and statements, and applies r when it is moderation.
func (s *Store) appendRecord(ctx context.Context, lookup moderationLookup, facts batchFacts, r automation.Record) (StoredRecord, bool, error) {
	r, e := normalizeObserved(r, s.now())
	if e != nil {
		return StoredRecord{Record: r}, false, e
	}
	if isRedactableKind(kindOf(r)) {
		if r, e = lookup.redactModerated(ctx, facts, r); e != nil {
			return StoredRecord{Record: r}, false, e
		}
	}
	if isModerationKind(kindOf(r)) {
		if e = s.moderate(ctx, lookup.tx, r); e != nil {
			return StoredRecord{Record: r}, false, e
		}
	}
	seq, inserted, e := insertEvent(ctx, lookup.stmts.insertEvent, r)
	if e != nil || !inserted {
		return StoredRecord{Record: r}, false, e
	}
	c := s.Cursor(seq)
	r.Cursor = &c
	return StoredRecord{Seq: seq, Record: r}, true, nil
}

// Lookups that decide whether moderation stored earlier removed a record.
const (
	tombstonedSQL     = "SELECT count(*) FROM tombstones WHERE channel=? AND message_id=?"
	behindBoundarySQL = "SELECT count(*) FROM moderation_boundaries WHERE channel=? AND before_at>=? AND (user_id='' AND user_login='' OR user_id=? AND user_id<>'' OR user_login=? AND user_login<>'')"
)

// moderationLookup answers, inside one AppendBatch transaction, whether
// moderation stored earlier removed a record or the parent it replies to.
// A record observed after its moderation is born redacted. stmts are the
// append statements bound to tx.
type moderationLookup struct {
	tx    *sql.Tx
	stmts appendStatements
}

// redactModerated returns r redacted when earlier moderation removed it, and
// with its reply preview blanked when that removed or may have removed the
// parent. facts is the batch's cache for the parent lookup; it stays out of
// moderationLookup so the per-batch map does not escape to the heap.
func (l moderationLookup) redactModerated(ctx context.Context, facts batchFacts, r automation.Record) (automation.Record, error) {
	erased, e := l.isErased(ctx, r)
	if e != nil {
		return r, e
	}
	r.Deleted = erased
	if r.Reply != nil {
		hidden, e := l.replyParentHidden(ctx, facts, r.Channel.Login, r.Reply.ParentID)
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

// isErased reports whether earlier moderation removed r: a message deletion
// that named its id (tombstone), a channel clear or a ban, timeout or clear
// of its author at or after its event time (boundary), or, for a user notice,
// a deleted legacy notice that erases it. Both counts scan into one n, which
// the driver forces to the heap, so a clean record costs one allocation.
func (l moderationLookup) isErased(ctx context.Context, r automation.Record) (bool, error) {
	var n int
	if e := l.stmts.tombstoned.QueryRowContext(ctx, r.Channel.Login, r.ID).Scan(&n); e != nil || n > 0 {
		return n > 0, e
	}
	if e := l.stmts.behindBoundary.QueryRowContext(ctx, r.Channel.Login, r.EventAt.UnixNano(), r.Author.ID, r.Author.Login).Scan(&n); e != nil || n > 0 {
		return n > 0, e
	}
	if kindOf(r) != kindUserNotice {
		return false, nil
	}
	return l.noticeErased(ctx, r)
}

// maxPayloadBytes caps the stored JSON payload of one normalized record.
const maxPayloadBytes = 1 << 20

const insertEventSQL = "INSERT OR IGNORE INTO events(channel,channel_id,kind,message_id,delivery_id,event_at,received_at,deleted,payload,author_id,author_login,reply_parent_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)"

// insertEvent stores normalized record r with insert, the prepared
// insertEventSQL, and returns its sequence. inserted is false when INSERT OR
// IGNORE kept a row the store already holds.
func insertEvent(ctx context.Context, insert *sql.Stmt, r automation.Record) (seq int64, inserted bool, err error) {
	payload, err := json.Marshal(r)
	if err != nil {
		return 0, false, err
	}
	if len(payload) > maxPayloadBytes {
		return 0, false, errors.New("normalized history record exceeds 1 MiB")
	}
	res, err := insert.ExecContext(ctx, r.Channel.Login, r.Channel.ID, r.Type, r.ID, r.DeliveryID, r.EventAt.UnixNano(), r.ReceivedAt.UnixNano(), r.Deleted, payload, r.Author.ID, r.Author.Login, replyParentID(r))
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
