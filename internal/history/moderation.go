package history

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/worxbend/twi/internal/automation"
)

// moderate applies deletion and reply redaction entirely in SQLite, bounding Go memory.
func (s *Store) moderate(ctx context.Context, tx *sql.Tx, r automation.Record) error {
	predicate := "channel=? AND kind IN ('message','user_notice')"
	args := []any{r.Channel.Login}
	if r.Type == "delete" || r.Type == "message_deleted" {
		if r.TargetMessageID == "" {
			return errors.New("message deletion lacks target identity")
		}
		predicate += " AND message_id=? AND message_id<>''"
		args = append(args, r.TargetMessageID)
		if _, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tombstones VALUES(?,?,?)", r.Channel.Login, r.TargetMessageID, r.EventAt.UnixNano()); e != nil {
			return e
		}
	} else if r.TargetUserID != "" {
		predicate += " AND json_extract(payload,'$.author.id')=?"
		args = append(args, r.TargetUserID)
	} else if r.Type == "user_banned" || r.Type == "user_timed_out" || r.Type == "user_messages_cleared" {
		if r.Author.Login == "" {
			return errors.New("user moderation lacks target identity")
		}
		predicate += " AND json_extract(payload,'$.author.login')=?"
		args = append(args, r.Author.Login)
	}
	if r.Type != "delete" && r.Type != "message_deleted" {
		userID, userLogin := r.TargetUserID, ""
		if userID == "" && (r.Type == "user_banned" || r.Type == "user_timed_out" || r.Type == "user_messages_cleared") {
			userLogin = r.Author.Login
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO moderation_boundaries VALUES(?,?,?,?) ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)", r.Channel.Login, userID, userLogin, r.EventAt.UnixNano()); e != nil {
			return e
		}
	}
	if _, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tombstones(channel,message_id,deleted_at) SELECT channel,message_id,"+strconv.FormatInt(r.EventAt.UnixNano(), 10)+" FROM events WHERE "+predicate+" AND message_id<>''", args...); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "UPDATE events SET deleted=1,payload=json_set(payload,'$.deleted',json('true'),'$.text','','$.fragments',json('null'),'$.system_text','','$.notice_parameters',json('null')) WHERE "+predicate+" AND deleted=0", args...); e != nil {
		return e
	}
	return redactReplyPreviews(ctx, tx, r.Channel.Login)
}
