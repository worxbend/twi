package sqlite

import (
	"context"
	"database/sql"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// Reply parent lookups by message_id. The indexed form requires a non-empty
// message_id, so SQLite can prove the partial index event_message_identity
// applies instead of walking the whole channel (PERF-031). An empty parent id
// can never use that index, so it keeps the legacy form, which also matches
// stored rows with an empty message_id. The indexed form and the boundary
// check are prepared append statements; the rare legacy form runs ad hoc.
const (
	replyParentStateSQL       = "SELECT COUNT(*),COALESCE(MAX(deleted),0) FROM events WHERE channel=? AND message_id=? AND message_id<>''"
	legacyReplyParentStateSQL = "SELECT COUNT(*),COALESCE(MAX(deleted),0) FROM events WHERE channel=? AND message_id=?"
	channelHasBoundarySQL     = "SELECT EXISTS(SELECT 1 FROM moderation_boundaries WHERE channel=?)"
)

// replyParentHidden reports whether a reply's parent preview must be redacted:
// the parent is tombstoned or deleted, or the parent is unseen and either a
// moderation boundary or a deleted legacy notice may have removed it.
func (l moderationLookup) replyParentHidden(ctx context.Context, facts batchFacts, channel, parentID string) (bool, error) {
	var n int
	if err := l.stmts.tombstoned.QueryRowContext(ctx, channel, parentID).Scan(&n); err != nil || n > 0 {
		return n > 0, err
	}
	var state *sql.Row
	if parentID == "" {
		state = l.tx.QueryRowContext(ctx, legacyReplyParentStateSQL, channel, parentID)
	} else {
		state = l.stmts.replyParentState.QueryRowContext(ctx, channel, parentID)
	}
	var count, maxDeleted int
	if err := state.Scan(&count, &maxDeleted); err != nil {
		return false, err
	}
	if maxDeleted > 0 {
		return true, nil
	}
	if count > 0 {
		return false, nil
	}
	if err := l.stmts.channelHasBoundary.QueryRowContext(ctx, channel).Scan(&n); err != nil {
		return false, err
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
	if err := tx.QueryRowContext(ctx, legacyNoticeErasedSQL, channel).Scan(&n); err != nil {
		return false, err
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
