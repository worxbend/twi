package sqlite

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

func TestDuplicateModerationDeliveryIsNoOp(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	ch := automation.Channel{ID: "alpha", Login: "alpha"}

	m1 := message("alpha", "m1", at)
	ban := automation.Record{
		Type:         "user_banned",
		Channel:      ch,
		DeliveryID:   "eventsub-ban-1",
		TargetUserID: "user",
		EventAt:      at.Add(time.Second),
		ReceivedAt:   at.Add(time.Second),
	}
	if _, err := s.AppendBatch(ctx, []automation.Record{m1, ban}); err != nil {
		t.Fatal(err)
	}

	m2 := message("alpha", "m2", at.Add(2*time.Second))
	if _, inserted, err := s.Append(ctx, m2); err != nil || !inserted {
		t.Fatalf("append m2 = %v, %v", inserted, err)
	}

	countEventUpdates(t, s)
	m3 := message("alpha", "m3", at.Add(3*time.Second))
	redelivered := ban
	redelivered.EventAt = at.Add(5 * time.Second)
	redelivered.ReceivedAt = at.Add(5 * time.Second)
	results, err := s.AppendBatch(ctx, []automation.Record{m3, redelivered})
	if err != nil {
		t.Fatal(err)
	}
	if !results[0].Inserted || results[1].Inserted {
		t.Fatalf("batch inserted = [%v, %v], want [true, false]", results[0].Inserted, results[1].Inserted)
	}
	if updates := takeEventUpdates(t, s); updates != 0 {
		t.Fatalf("duplicate moderation updated %d rows, want 0", updates)
	}
	if results[0].Record.Deleted || results[0].Record.Text != "body" {
		t.Fatalf("m3 returned %+v, want live message", results[0].Record)
	}
	var beforeAt int64
	if err := s.db.QueryRow("SELECT before_at FROM moderation_boundaries WHERE channel='alpha' AND user_id='user'").Scan(&beforeAt); err != nil {
		t.Fatal(err)
	}
	if beforeAt != ban.EventAt.UnixNano() {
		t.Fatalf("boundary before_at = %d, want %d", beforeAt, ban.EventAt.UnixNano())
	}
	assertLines(t, "newer messages remain live",
		queryLines(t, s.db, "SELECT message_id||' '||deleted||' '||json_extract(payload,'$.text') FROM events WHERE message_id IN ('m1','m2','m3') ORDER BY seq"),
		[]string{"m1 1 ", "m2 0 body", "m3 0 body"},
	)
}

func TestDelayedNonDeletionModerationPreservesNewerMessages(t *testing.T) {
	ch := automation.Channel{ID: "alpha", Login: "alpha"}
	cases := []struct {
		kind string
		mod  automation.Record
	}{
		{kind: "chat_cleared"},
		{kind: "user_banned", mod: automation.Record{TargetUserID: "user"}},
		{kind: "user_timed_out", mod: automation.Record{TargetUserID: "user"}},
		{kind: "user_messages_cleared", mod: automation.Record{Author: automation.Author{Login: "viewer"}}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			at := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)

			earlier := message("alpha", "earlier", at)
			earlier.Author.Login = "viewer"
			newer := message("alpha", "newer", at.Add(2*time.Second))
			newer.Author.Login = "viewer"
			postReply := message("alpha", "post-reply", at.Add(2*time.Second))
			postReply.Author = automation.Author{ID: "other", Login: "other"}
			postReply.Reply = &automation.Reply{ParentID: "earlier", Text: "earlier preview"}
			if _, err := s.AppendBatch(ctx, []automation.Record{earlier, newer, postReply}); err != nil {
				t.Fatal(err)
			}

			mod := tc.mod
			mod.Type, mod.Channel = tc.kind, ch
			mod.EventAt, mod.ReceivedAt = at.Add(time.Second), at.Add(3*time.Second)
			if _, inserted, err := s.Append(ctx, mod); err != nil || !inserted {
				t.Fatalf("append %s = %v, %v", tc.kind, inserted, err)
			}

			assertLines(t, "event states",
				queryLines(t, s.db, "SELECT message_id||' '||deleted||' '||json_extract(payload,'$.text')||' '||COALESCE(json_extract(payload,'$.reply.text'),'<none>') FROM events WHERE kind='message' ORDER BY seq"),
				[]string{"earlier 1  <none>", "newer 0 body <none>", "post-reply 0 body "},
			)
			assertLines(t, "tombstones",
				queryLines(t, s.db, "SELECT message_id FROM tombstones WHERE channel='alpha' ORDER BY message_id"),
				[]string{"earlier"},
			)
		})
	}
}
