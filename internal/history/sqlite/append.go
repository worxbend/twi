package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// Append is AppendBatch of one record. The bool is false when the record was
// already stored; a reader Store returns history.ErrReadOnly.
func (s *Store) Append(ctx context.Context, r automation.Record) (history.StoredRecord, bool, error) {
	results, err := s.AppendBatch(ctx, []automation.Record{r})
	if err != nil {
		return history.StoredRecord{Record: r}, false, err
	}
	return results[0].StoredRecord, results[0].Inserted, nil
}

// AppendBatch atomically commits at most MaxBatch observed records, in input order.
// Moderation in a batch affects earlier records and prevents later resurrection.
func (s *Store) AppendBatch(ctx context.Context, records []automation.Record) ([]history.AppendResult, error) {
	if s == nil {
		return nil, errStoreClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := requireWriter(s); err != nil {
		return nil, err
	}
	if len(records) == 0 || len(records) > history.MaxBatch {
		return nil, errors.New("history batch requires 1 to 100 records")
	}
	if err := reserveDisk(s.path); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, storageError(err)
	}
	defer tx.Rollback()
	lookup := moderationLookup{tx: tx, stmts: s.appendSQL.bind(ctx, tx)}
	results := make([]history.AppendResult, 0, len(records))
	moderation := batchModeration{}
	facts := batchFacts{}
	for i, record := range records {
		stored, inserted, err := appendRecord(ctx, s, lookup, facts, record)
		if err != nil {
			return nil, storageError(err)
		}
		if inserted {
			moderation.observe(i, stored.Record)
			facts.observe(stored.Record)
		}
		results = append(results, history.AppendResult{StoredRecord: stored, Inserted: inserted})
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
	if history.IsModerationKind(history.KindOf(r)) {
		m[r.Channel.Login] = i
	}
}

// changed reports whether moderation later in the batch may have changed the
// row of result i after it was inserted. moderate only changes message and
// user notice rows of its own channel; a record appended after the channel's
// last moderation was already redacted by appendRecord's lookups.
func (m batchModeration) changed(i int, result history.AppendResult) bool {
	last, moderated := m[result.Record.Channel.Login]
	return result.Inserted && moderated && i < last && history.IsRedactableKind(history.KindOf(result.Record))
}

// appendRecord normalizes, redacts and stores r through lookup, the batch's
// transaction and statements, and applies r when it is moderation.
func appendRecord(ctx context.Context, s *Store, lookup moderationLookup, facts batchFacts, r automation.Record) (history.StoredRecord, bool, error) {
	r, err := history.NormalizeObserved(r, storeNow(s))
	if err != nil {
		return history.StoredRecord{Record: r}, false, err
	}
	kind := history.KindOf(r)
	if history.IsRedactableKind(kind) {
		if r, err = lookup.redactModerated(ctx, facts, r); err != nil {
			return history.StoredRecord{Record: r}, false, err
		}
	}
	if history.IsModerationKind(kind) {
		if err = validateModerationTarget(r); err != nil {
			return history.StoredRecord{Record: r}, false, err
		}
	}
	seq, inserted, err := insertEvent(ctx, lookup.stmts.insertEvent, r)
	if err != nil || !inserted {
		return history.StoredRecord{Record: r}, false, err
	}
	if history.IsModerationKind(kind) {
		if err = moderate(ctx, lookup.tx, r); err != nil {
			return history.StoredRecord{Record: r}, false, err
		}
	}
	c := s.Cursor(seq)
	r.Cursor = &c
	return history.StoredRecord{Seq: seq, Record: r}, true, nil
}

// Lookups that decide whether moderation stored earlier removed a record.
// tombstonedSQL asks whether a message deletion named an id. erasedSQL asks
// that or whether a channel clear or a ban, timeout or clear of the author at
// or after the event time (a boundary) removed the record, in one statement:
// every database/sql statement execution costs about 20 allocations.
const (
	tombstonedSQL = "SELECT count(*) FROM tombstones WHERE channel=? AND message_id=?"
	erasedSQL     = "SELECT EXISTS(SELECT 1 FROM tombstones WHERE channel=?1 AND message_id=?2) OR EXISTS(SELECT 1 FROM moderation_boundaries WHERE channel=?1 AND before_at>=?3 AND (user_id='' AND user_login='' OR user_id=?4 AND user_id<>'' OR user_login=?5 AND user_login<>''))"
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
	erased, err := l.isErased(ctx, r)
	if err != nil {
		return r, err
	}
	r.Deleted = erased
	if r.Reply != nil {
		hidden, err := l.replyParentHidden(ctx, facts, r.Channel.Login, r.Reply.ParentID)
		if err != nil {
			return r, err
		}
		if hidden {
			history.RedactReply(&r)
		}
	}
	if r.Deleted {
		history.Redact(&r)
	}
	return r, nil
}

// isErased reports whether earlier moderation removed r: a message deletion
// that named its id (tombstone), a channel clear or a ban, timeout or clear
// of its author at or after its event time (boundary), or, for a user notice,
// a deleted legacy notice that erases it. One erasedSQL execution answers the
// tombstone and boundary checks, so a clean message pays for one statement
// instead of two.
func (l moderationLookup) isErased(ctx context.Context, r automation.Record) (bool, error) {
	var n int
	if err := l.stmts.erased.QueryRowContext(ctx, r.Channel.Login, r.ID, r.EventAt.UnixNano(), r.Author.ID, r.Author.Login).Scan(&n); err != nil || n > 0 {
		return n > 0, err
	}
	if history.KindOf(r) != history.KindUserNotice {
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
