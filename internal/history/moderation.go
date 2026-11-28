package history

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/worxbend/twi/internal/automation"
)

// Moderation row filters. The user filters match the schema 8 indexed
// columns. Their non-empty condition lets SQLite prove the partial index
// applies (PERF-031) and changes no result: a bound target is never empty.
const (
	moderatedKindsSQL    = "channel=? AND kind IN ('message','user_notice')"
	authorIDPredicate    = " AND author_id=? AND author_id<>''"
	authorLoginPredicate = " AND author_login=? AND author_login<>''"
)

// moderate applies deletion and reply redaction entirely in SQLite, bounding Go memory.
func (s *Store) moderate(ctx context.Context, tx *sql.Tx, r automation.Record) error {
	predicate := moderatedKindsSQL
	args := []any{r.Channel.Login}
	if isMessageDeletion(r) {
		if r.TargetMessageID == "" {
			return errors.New("message deletion lacks target identity")
		}
		predicate += " AND message_id=? AND message_id<>''"
		args = append(args, r.TargetMessageID)
		if _, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tombstones VALUES(?,?,?)", r.Channel.Login, r.TargetMessageID, r.EventAt.UnixNano()); e != nil {
			return e
		}
	} else if r.TargetUserID != "" {
		predicate += authorIDPredicate
		args = append(args, r.TargetUserID)
	} else if isUserModeration(r) {
		if r.Author.Login == "" {
			return errors.New("user moderation lacks target identity")
		}
		predicate += authorLoginPredicate
		args = append(args, r.Author.Login)
	}
	if !isMessageDeletion(r) {
		userID, userLogin := r.TargetUserID, ""
		if userID == "" && isUserModeration(r) {
			userLogin = r.Author.Login
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO moderation_boundaries VALUES(?,?,?,?) ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)", r.Channel.Login, userID, userLogin, r.EventAt.UnixNano()); e != nil {
			return e
		}
	}
	if _, e := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tombstones(channel,message_id,deleted_at) SELECT channel,message_id,"+strconv.FormatInt(r.EventAt.UnixNano(), 10)+" FROM events WHERE "+predicate+" AND message_id<>''", args...); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, redactRowsSQL(predicate), args...); e != nil {
		return e
	}
	parents, parentArgs := replyParents(r, predicate, args)
	if parents == "" {
		return nil
	}
	_, e := tx.ExecContext(ctx, replyPreviewsSQL(parents), append([]any{r.Channel.Login}, parentArgs...)...)
	return e
}

func isMessageDeletion(r automation.Record) bool {
	return r.Type == "delete" || r.Type == "message_deleted"
}

func isUserModeration(r automation.Record) bool {
	return r.Type == "user_banned" || r.Type == "user_timed_out" || r.Type == "user_messages_cleared"
}

// replyParents selects the message ids whose stored replies lose their parent
// preview once r removes the rows predicate selects. A channel clear selects
// none: it deletes, and so already redacts, every reply it could reach.
func replyParents(r automation.Record, predicate string, args []any) (string, []any) {
	if isMessageDeletion(r) {
		return "?", []any{r.TargetMessageID}
	}
	if predicate == moderatedKindsSQL {
		return "", nil
	}
	return "SELECT message_id FROM events WHERE " + predicate + " AND message_id<>''", args
}

// redactRowsSQL marks the live rows predicate selects deleted and blanks
// their bodies, including a populated reply preview. A null reply stays null.
func redactRowsSQL(predicate string) string {
	return "UPDATE events SET deleted=1,payload=json_set(CASE WHEN json_type(payload,'$.reply')='object' AND json_extract(payload,'$.reply.text')<>'' THEN json_set(payload,'$.reply.text','') ELSE payload END,'$.deleted',json('true'),'$.text','','$.fragments',json('null'),'$.system_text','','$.notice_parameters',json('null')) WHERE " + predicate + " AND deleted=0"
}

// replyPreviewsSQL blanks the populated preview of every stored reply in one
// channel whose parent id is in parents. reply_parent_id is set only for a
// reply object, so a null reply stays null.
func replyPreviewsSQL(parents string) string {
	return "UPDATE events SET payload=json_set(payload,'$.reply.text','') WHERE channel=? AND reply_parent_id IN (" + parents + ") AND reply_parent_id<>'' AND kind IN ('message','user_notice') AND json_extract(payload,'$.reply.text')<>''"
}
