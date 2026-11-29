package sqlite

import (
	"context"
	"database/sql"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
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
func (l moderationLookup) replyParentHidden(ctx context.Context, facts batchFacts, channel, parentID string) (bool, error) {
	deletedSQL, boundarySQL := replyParentDeletedSQL, replyParentBoundarySQL
	if parentID == "" {
		deletedSQL, boundarySQL = legacyReplyParentDeletedSQL, legacyReplyParentBoundarySQL
	}
	var n int
	if e := l.tx.QueryRowContext(ctx, deletedSQL, channel, parentID, channel, parentID).Scan(&n); e != nil {
		return false, e
	}
	if n > 0 {
		return true, nil
	}
	if e := l.tx.QueryRowContext(ctx, boundarySQL, channel, channel, parentID).Scan(&n); e != nil {
		return false, e
	}
	if n > 0 {
		return true, nil
	}
	return facts.legacyNoticeErased(ctx, l.tx, channel)
}

// legacyNoticeErasedSQL counts a channel's deleted user notices with a legacy
// identity. Schema 8's event_deleted_notice index bounds it to the channel's
// deleted notices instead of every row (PERF-001).
var legacyNoticeErasedSQL = "SELECT count(*) FROM events e WHERE channel=? AND kind='user_notice' AND deleted=1 AND " + legacyNoticeIdentitySQL(eventAlias)

// batchFacts caches, per channel, whether the channel holds a deleted user
// notice with a legacy identity, so one AppendBatch transaction asks at most
// once per channel until a record may change the answer.
type batchFacts map[string]bool

func (f batchFacts) legacyNoticeErased(ctx context.Context, tx *sql.Tx, channel string) (bool, error) {
	if erased, cached := f[channel]; cached {
		return erased, nil
	}
	var n int
	if e := tx.QueryRowContext(ctx, legacyNoticeErasedSQL, channel).Scan(&n); e != nil {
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
	if history.KindOf(r) != history.KindMessage {
		delete(f, r.Channel.Login)
	}
}

// replyParentID is the value of the schema 8 reply_parent_id column: the
// parent message id of a reply, or empty for any other record.
func replyParentID(r automation.Record) string {
	if r.Reply == nil {
		return ""
	}
	return r.Reply.ParentID
}
