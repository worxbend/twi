package history

import (
	"context"
	"database/sql"

	"github.com/worxbend/twi/internal/automation"
)

// reconcileRedaction persists redaction into old bodies (schema 7). It preserves
// store identity, sequence numbers and cursor positions; FTS triggers run in tx.
func reconcileRedaction(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO moderation_boundaries(channel,user_id,user_login,before_at)
 SELECT channel,COALESCE(json_extract(payload,'$.target_user_id'),''),CASE WHEN COALESCE(json_extract(payload,'$.target_user_id'),'')='' THEN COALESCE(json_extract(payload,'$.author.login'),'') ELSE '' END,MAX(event_at)
 FROM events WHERE kind='user_messages_cleared' AND (COALESCE(json_extract(payload,'$.target_user_id'),'')<>'' OR COALESCE(json_extract(payload,'$.author.login'),'')<>'') GROUP BY 1,2,3
 ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE events AS e SET deleted=1,payload=json_set(payload,'$.deleted',json('true'),'$.text','','$.fragments',json('null'),'$.system_text','','$.notice_parameters',json('null')) WHERE `+effectiveDeletedSQL(eventAlias))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE events AS e SET payload=json_set(payload,'$.reply.text','') WHERE `+replyRedactionSQL())
	return err
}

// protectDecoded enforces logical redaction in read-only legacy stores too.
func protectDecoded(r *automation.Record, deleted, replyDeleted bool) {
	r.Deleted = deleted
	if deleted {
		redact(r)
	}
	if replyDeleted && r.Reply != nil {
		r.Reply.Text = ""
	}
}
