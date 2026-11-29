package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// Moderation row filters. The user filters match the schema 8 indexed
// columns. Their non-empty condition lets SQLite prove the partial index
// applies (PERF-031) and changes no result: a bound target is never empty.
const (
	moderatedKindsSQL    = "channel=? AND kind IN ('message','user_notice')"
	authorIDPredicate    = " AND author_id=? AND author_id<>''"
	authorLoginPredicate = " AND author_login=? AND author_login<>''"
)

// tombstoneRowsSQL starts the statement that tombstones the ids of the rows a
// moderation removes, deleted at the moderation's bound event time.
const tombstoneRowsSQL = "INSERT OR IGNORE INTO tombstones(channel,message_id,deleted_at) SELECT channel,message_id,?"

// moderate applies deletion and reply redaction entirely in SQLite, bounding Go memory.
func (s *Store) moderate(ctx context.Context, tx *sql.Tx, r automation.Record) error {
	predicate := moderatedKindsSQL
	args := []any{r.Channel.Login}
	if history.IsMessageDeletion(history.KindOf(r)) {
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
	} else if history.IsUserScopedModeration(history.KindOf(r)) {
		if r.Author.Login == "" {
			return errors.New("user moderation lacks target identity")
		}
		predicate += authorLoginPredicate
		args = append(args, r.Author.Login)
	}
	if !history.IsMessageDeletion(history.KindOf(r)) {
		userID, userLogin := r.TargetUserID, ""
		if userID == "" && history.IsUserScopedModeration(history.KindOf(r)) {
			userLogin = r.Author.Login
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO moderation_boundaries VALUES(?,?,?,?) ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)", r.Channel.Login, userID, userLogin, r.EventAt.UnixNano()); e != nil {
			return e
		}
	}
	if _, e := tx.ExecContext(ctx, tombstoneRowsSQL+" FROM events WHERE "+predicate+" AND message_id<>''", append([]any{r.EventAt.UnixNano()}, args...)...); e != nil {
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

// replyParents selects the message ids whose stored replies lose their parent
// preview once r removes the rows predicate selects. A channel clear selects
// none: it deletes, and so already redacts, every reply it could reach.
func replyParents(r automation.Record, predicate string, args []any) (string, []any) {
	if history.IsMessageDeletion(history.KindOf(r)) {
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
	blankedReply := "CASE WHEN " + hasReplyObject("payload") + " AND " + payloadReplyText + "<>'' THEN " + blankReplyTextJSON("payload") + " ELSE payload END"
	return "UPDATE events SET deleted=1,payload=" + markDeletedJSON(blankedReply) + " WHERE " + predicate + " AND deleted=0"
}

// replyPreviewsSQL blanks the populated preview of every stored reply in one
// channel whose parent id is in parents. reply_parent_id is set only for a
// reply object, so a null reply stays null.
func replyPreviewsSQL(parents string) string {
	return "UPDATE events SET payload=" + blankReplyTextJSON("payload") + " WHERE channel=? AND reply_parent_id IN (" + parents + ") AND reply_parent_id<>'' AND kind IN ('message','user_notice') AND " + payloadReplyText + "<>''"
}
