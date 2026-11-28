package history

import (
	"context"
	"database/sql"
)

// replyParentHidden reports whether a reply's parent preview must be redacted:
// the parent is deleted, a moderation boundary may have removed a parent the
// store never saw, or legacy deleted notices make the parent unknowable.
func replyParentHidden(ctx context.Context, tx *sql.Tx, channel, parentID string) (bool, error) {
	var n int
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT message_id FROM tombstones WHERE channel=? AND message_id=? UNION SELECT message_id FROM events WHERE channel=? AND message_id=? AND deleted=1)", channel, parentID, channel, parentID).Scan(&n); e != nil {
		return false, e
	}
	if n > 0 {
		return true, nil
	}
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM moderation_boundaries WHERE channel=? AND NOT EXISTS(SELECT 1 FROM events WHERE channel=? AND message_id=?)", channel, channel, parentID).Scan(&n); e != nil {
		return false, e
	}
	if n > 0 {
		return true, nil
	}
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM events e WHERE channel=? AND kind='user_notice' AND deleted=1 AND "+legacyNoticeIdentity, channel).Scan(&n); e != nil {
		return false, e
	}
	return n > 0, nil
}
