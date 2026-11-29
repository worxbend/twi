package sqlite

import (
	"context"
	"database/sql"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// reconcileRedaction persists redaction into old bodies (schema 7). It preserves
// store identity, sequence numbers and cursor positions; FTS triggers run in tx.
func reconcileRedaction(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, reconcileBoundariesSQL)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, reconcileRemovedRowsSQL)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, reconcileReplyPreviewsSQL)
	return err
}

// The schema 7 reconciliation statements, in the order reconcileRedaction runs them.
var (
	reconcileBoundariesSQL = `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at)
 SELECT channel,COALESCE(` + payloadTargetUserID + `,''),CASE WHEN COALESCE(` + payloadTargetUserID + `,'')='' THEN COALESCE(` + payloadAuthorLogin + `,'') ELSE '' END,MAX(event_at)
 FROM events WHERE kind='user_messages_cleared' AND (COALESCE(` + payloadTargetUserID + `,'')<>'' OR COALESCE(` + payloadAuthorLogin + `,'')<>'') GROUP BY 1,2,3
 ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`
	reconcileRemovedRowsSQL   = `UPDATE events AS e SET deleted=1,payload=` + markDeletedJSON("payload") + ` WHERE ` + effectiveDeletedSQL(eventAlias)
	reconcileReplyPreviewsSQL = `UPDATE events AS e SET payload=` + blankReplyTextJSON("payload") + ` WHERE ` + replyRedactionSQL()
)

// protectDecoded enforces logical redaction in read-only legacy stores too.
func protectDecoded(r *automation.Record, deleted, replyDeleted bool) {
	r.Deleted = deleted
	if deleted {
		history.Redact(r)
	}
	if replyDeleted && r.Reply != nil {
		r.Reply.Text = ""
	}
}
