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

// validateModerationTarget rejects moderation records missing the identity
// required to scope their redaction before anything is written.
func validateModerationTarget(r automation.Record) error {
	kind := history.KindOf(r)
	if history.IsMessageDeletion(kind) && r.TargetMessageID == "" {
		return errors.New("message deletion lacks target identity")
	}
	if history.IsUserScopedModeration(kind) && r.TargetUserID == "" && r.Author.Login == "" {
		return errors.New("user moderation lacks target identity")
	}
	return nil
}

// moderate applies deletion and reply redaction entirely in SQLite, bounding Go memory.
func moderate(ctx context.Context, tx *sql.Tx, r automation.Record) error {
	if err := validateModerationTarget(r); err != nil {
		return err
	}
	kind := history.KindOf(r)
	predicate := moderatedKindsSQL
	args := []any{r.Channel.Login}
	if history.IsMessageDeletion(kind) {
		predicate += " AND message_id=? AND message_id<>''"
		args = append(args, r.TargetMessageID)
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO tombstones VALUES(?,?,?)", r.Channel.Login, r.TargetMessageID, r.EventAt.UnixNano()); err != nil {
			return err
		}
	} else {
		userID, userLogin := "", ""
		timePredicate := " AND event_at<=?"
		if r.TargetUserID != "" {
			predicate += authorIDPredicate
			args = append(args, r.TargetUserID)
			userID, timePredicate = r.TargetUserID, " AND +event_at<=?"
		} else if history.IsUserScopedModeration(kind) {
			predicate += authorLoginPredicate
			args = append(args, r.Author.Login)
			userLogin, timePredicate = r.Author.Login, " AND +event_at<=?"
		}
		// Unary + on user-scoped moderation disqualifies event_channel_time so
		// SQLite keeps the narrower event_author_id/event_author_login index.
		predicate += timePredicate
		args = append(args, r.EventAt.UnixNano())
		if _, err := tx.ExecContext(ctx, "INSERT INTO moderation_boundaries VALUES(?,?,?,?) ON CONFLICT(channel,user_id,user_login) DO UPDATE SET before_at=MAX(before_at,excluded.before_at)", r.Channel.Login, userID, userLogin, r.EventAt.UnixNano()); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, tombstoneRowsSQL+" FROM events WHERE "+predicate+" AND message_id<>''", append([]any{r.EventAt.UnixNano()}, args...)...); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, redactRowsSQL(predicate), args...); err != nil {
		return err
	}
	parents, parentArgs := replyParents(r, predicate, args)
	if parents == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, replyPreviewsSQL(parents), append([]any{r.Channel.Login}, parentArgs...)...)
	return err
}

// replyParents selects the message ids whose stored replies lose their parent
// preview once r removes the rows predicate selects.
func replyParents(r automation.Record, predicate string, args []any) (string, []any) {
	kind := history.KindOf(r)
	if history.IsMessageDeletion(kind) {
		return "?", []any{r.TargetMessageID}
	}
	if kind == history.KindChatCleared || history.IsUserScopedModeration(kind) {
		return "SELECT message_id FROM events WHERE " + predicate + " AND message_id<>''", args
	}
	return "", nil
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
