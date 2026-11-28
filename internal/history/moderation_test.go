package history

import (
	"context"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// TestTargetedModerationRedactsRepliesAtRest pins schema 8's targeted reply
// redaction on the stored payloads: a ban blanks the preview of replies to
// the banned user and of the banned user's own replies, a message deletion
// blanks replies to that message, and every other preview stays.
func TestTargetedModerationRedactsRepliesAtRest(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	byAuthor := func(id, login string, parent *automation.Reply) automation.Record {
		r := message("alpha", id, at)
		r.Author = automation.Author{Login: login}
		r.Reply = parent
		return r
	}
	records := []automation.Record{
		byAuthor("bob-parent", "bob", nil),
		byAuthor("dave-parent", "dave", nil),
		byAuthor("reply-to-bob", "carol", &automation.Reply{ParentID: "bob-parent", Text: "bob body"}),
		byAuthor("bob-reply", "bob", &automation.Reply{ParentID: "dave-parent", Text: "dave body"}),
		byAuthor("reply-to-dave", "carol", &automation.Reply{ParentID: "dave-parent", Text: "dave body"}),
	}
	if _, err := s.AppendBatch(ctx, records); err != nil {
		t.Fatal(err)
	}
	ban := automation.Record{Type: "user_banned", Channel: records[0].Channel, Author: automation.Author{Login: "bob"}, EventAt: at.Add(time.Second), ReceivedAt: at.Add(time.Second)}
	if _, _, err := s.Append(ctx, ban); err != nil {
		t.Fatal(err)
	}
	previews := "SELECT message_id||' '||COALESCE(json_extract(payload,'$.reply.text'),'<none>') FROM events WHERE reply_parent_id<>'' ORDER BY seq"
	assertLines(t, "after ban", queryLines(t, s.db, previews), []string{"reply-to-bob ", "bob-reply ", "reply-to-dave dave body"})

	deletion := automation.Record{Type: "message_deleted", Channel: records[0].Channel, TargetMessageID: "dave-parent", EventAt: at.Add(2 * time.Second), ReceivedAt: at.Add(2 * time.Second)}
	if _, _, err := s.Append(ctx, deletion); err != nil {
		t.Fatal(err)
	}
	assertLines(t, "after deletion", queryLines(t, s.db, previews), []string{"reply-to-bob ", "bob-reply ", "reply-to-dave "})
}
