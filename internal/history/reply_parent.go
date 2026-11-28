package history

import (
	"context"
	"database/sql"

	"github.com/worxbend/twi/internal/automation"
)

// Reply parent lookups by message_id. The indexed forms also require a
// non-empty message_id, so SQLite can prove the partial index
// event_message_identity applies instead of walking the whole channel
// (PERF-031). An empty parent id can never use that index, so it keeps the
// legacy forms, which also match stored rows with an empty message_id.
const (
	replyParentDeletedSQL        = "SELECT count(*) FROM (SELECT message_id FROM tombstones WHERE channel=? AND message_id=? UNION SELECT message_id FROM events WHERE channel=? AND message_id=? AND message_id<>'' AND deleted=1)"
	replyParentBoundarySQL       = "SELECT count(*) FROM moderation_boundaries WHERE channel=? AND NOT EXISTS(SELECT 1 FROM events WHERE channel=? AND message_id=? AND message_id<>'')"
	legacyReplyParentDeletedSQL  = "SELECT count(*) FROM (SELECT message_id FROM tombstones WHERE channel=? AND message_id=? UNION SELECT message_id FROM events WHERE channel=? AND message_id=? AND deleted=1)"
	legacyReplyParentBoundarySQL = "SELECT count(*) FROM moderation_boundaries WHERE channel=? AND NOT EXISTS(SELECT 1 FROM events WHERE channel=? AND message_id=?)"
)

// replyParentHidden reports whether a reply's parent preview must be redacted:
// the parent is deleted, a moderation boundary may have removed a parent the
// store never saw, or legacy deleted notices make the parent unknowable.
func replyParentHidden(ctx context.Context, tx *sql.Tx, facts batchFacts, channel, parentID string) (bool, error) {
	deletedSQL, boundarySQL := replyParentDeletedSQL, replyParentBoundarySQL
	if parentID == "" {
		deletedSQL, boundarySQL = legacyReplyParentDeletedSQL, legacyReplyParentBoundarySQL
	}
	var n int
	if e := tx.QueryRowContext(ctx, deletedSQL, channel, parentID, channel, parentID).Scan(&n); e != nil {
		return false, e
	}
	if n > 0 {
		return true, nil
	}
	if e := tx.QueryRowContext(ctx, boundarySQL, channel, channel, parentID).Scan(&n); e != nil {
		return false, e
	}
	if n > 0 {
		return true, nil
	}
	return facts.legacyNoticeErased(ctx, tx, channel)
}

// batchFacts caches, per channel, whether the channel holds a deleted user
// notice with a legacy identity. Finding out walks the whole channel
// (PERF-001), so one AppendBatch transaction asks at most once per channel
// until a record may change the answer.
type batchFacts map[string]bool

func (f batchFacts) legacyNoticeErased(ctx context.Context, tx *sql.Tx, channel string) (bool, error) {
	if erased, cached := f[channel]; cached {
		return erased, nil
	}
	var n int
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM events e WHERE channel=? AND kind='user_notice' AND deleted=1 AND "+legacyNoticeIdentity, channel).Scan(&n); e != nil {
		return false, e
	}
	f[channel] = n > 0
	return n > 0, nil
}

// observe drops the cached fact for the channel of a just-appended record
// that may have changed it. Moderation marks rows deleted, and a stored user
// notice may itself be a deleted legacy notice. Only message records are
// known to leave the fact alone.
func (f batchFacts) observe(r automation.Record) {
	if r.Type != "message" {
		delete(f, r.Channel.Login)
	}
}

// redactReplyPreviews blanks the parent preview of every stored reply in
// channel that is deleted itself or whose parent is tombstoned.
func redactReplyPreviews(ctx context.Context, tx *sql.Tx, channel string) error {
	// Retain a null reply as null; redact only populated previews.
	_, e := tx.ExecContext(ctx, `UPDATE events SET payload=json_set(payload,'$.reply.text','') WHERE channel=? AND kind IN ('message','user_notice') AND json_type(payload,'$.reply')='object' AND json_extract(payload,'$.reply.text')<>'' AND (deleted=1 OR json_extract(payload,'$.reply.parent_id') IN (SELECT message_id FROM tombstones WHERE channel=?))`, channel, channel)
	return e
}
