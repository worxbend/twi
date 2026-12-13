package sqlite

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// redactionOutcome is one appended record whose earlier moderation decides
// what of it survives: its body, and the preview of the parent it replies to.
type redactionOutcome struct {
	name        string
	setup       []automation.Record
	record      automation.Record
	wantDeleted bool
	wantText    string
	wantReply   string
}

// redactionOutcomes covers each rule that makes an observed record born
// redacted, plus a clean record that keeps everything.
func redactionOutcomes(at time.Time) []redactionOutcome {
	channel := automation.Channel{ID: "alpha", Login: "alpha"}
	deleteID := func(id string) automation.Record {
		return automation.Record{Type: "message_deleted", Channel: channel, TargetMessageID: id, EventAt: at, ReceivedAt: at}
	}
	ban := func(userID string) automation.Record {
		return automation.Record{Type: "user_banned", Channel: channel, TargetUserID: userID, EventAt: at, ReceivedAt: at}
	}
	notice := func(id string, eventAt time.Time) automation.Record {
		r := message("alpha", id, eventAt)
		r.Type = "user_notice"
		r.SystemText = "system body"
		return r
	}
	reply := func(parentID string) automation.Record {
		r := message("alpha", "reply", at.Add(time.Second))
		r.Author.ID = "replier"
		r.Reply = &automation.Reply{ParentID: parentID, Text: "parent body"}
		return r
	}
	erasedLegacyNotice := []automation.Record{notice("sub", at), deleteID("sub")}
	return []redactionOutcome{
		{name: "tombstoned id", setup: []automation.Record{deleteID("late")}, record: message("alpha", "late", at.Add(time.Second)), wantDeleted: true},
		{name: "behind moderation boundary", setup: []automation.Record{ban("user")}, record: message("alpha", "early", at.Add(-time.Second)), wantDeleted: true},
		{name: "erased by deleted legacy notice", setup: erasedLegacyNotice, record: notice("later-notice", at.Add(-time.Second)), wantDeleted: true},
		{name: "deleted reply parent", setup: []automation.Record{message("alpha", "parent", at), deleteID("parent")}, record: reply("parent"), wantText: "body"},
		{name: "unknown parent behind boundary", setup: []automation.Record{ban("someone")}, record: reply("unseen"), wantText: "body"},
		{name: "unknown parent with deleted legacy notice", setup: erasedLegacyNotice, record: reply("unseen"), wantText: "body"},
		{name: "clean record", record: reply("unseen"), wantText: "body", wantReply: "parent body"},
	}
}

// TestAppendRecordRedactionOutcomes pins DATA-006: a record observed after
// moderation is born redacted, both in the returned record and at rest.
func TestAppendRecordRedactionOutcomes(t *testing.T) {
	for _, tc := range redactionOutcomes(time.Now().UTC()) {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			for _, r := range tc.setup {
				if _, _, err := s.Append(ctx, r); err != nil {
					t.Fatal(err)
				}
			}
			got, inserted, err := s.Append(ctx, tc.record)
			if err != nil || !inserted {
				t.Fatalf("append = inserted %v, err %v", inserted, err)
			}
			reply := ""
			if got.Record.Reply != nil {
				reply = got.Record.Reply.Text
			}
			if got.Record.Deleted != tc.wantDeleted || got.Record.Text != tc.wantText || reply != tc.wantReply {
				t.Fatalf("returned deleted=%v text=%q reply=%q, want %v %q %q", got.Record.Deleted, got.Record.Text, reply, tc.wantDeleted, tc.wantText, tc.wantReply)
			}
			var deleted bool
			var text, stored string
			row := s.db.QueryRow("SELECT deleted,json_extract(payload,'$.text'),COALESCE(json_extract(payload,'$.reply.text'),'') FROM events WHERE seq=?", got.Seq)
			if err := row.Scan(&deleted, &text, &stored); err != nil {
				t.Fatal(err)
			}
			if deleted != tc.wantDeleted || text != tc.wantText || stored != tc.wantReply {
				t.Fatalf("stored deleted=%v text=%q reply=%q, want %v %q %q", deleted, text, stored, tc.wantDeleted, tc.wantText, tc.wantReply)
			}
		})
	}
}

// TestAppendBatchReturnsStoredRecords pins what AppendBatch returns: each
// inserted record as stored, with its sequence and cursor, whether or not
// moderation in the batch changed earlier rows.
func TestAppendBatchReturnsStoredRecords(t *testing.T) {
	at := time.Now().UTC()
	notice := message("alpha", "notice", at)
	notice.Type, notice.SystemText = "user_notice", "system body"
	ban := automation.Record{Type: "user_banned", Channel: notice.Channel, TargetUserID: "user", EventAt: at.Add(time.Second), ReceivedAt: at.Add(time.Second)}
	batches := map[string][]automation.Record{
		"messages and notices": {message("alpha", "first", at), notice},
		"with moderation":      {message("alpha", "first", at), notice, ban},
	}
	for name, batch := range batches {
		t.Run(name, func(t *testing.T) {
			s := fixture(t)
			results, err := s.AppendBatch(context.Background(), batch)
			if err != nil {
				t.Fatal(err)
			}
			assertReturnedAsStored(t, s, results)
		})
	}
}

// assertReturnedAsStored fails unless every result was inserted and matches
// its stored payload, with its own sequence and cursor.
func assertReturnedAsStored(t *testing.T, s *Store, results []history.AppendResult) {
	t.Helper()
	for _, result := range results {
		var payload []byte
		if err := s.db.QueryRow("SELECT payload FROM events WHERE seq=?", result.Seq).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		var stored automation.Record
		if err := json.Unmarshal(payload, &stored); err != nil {
			t.Fatal(err)
		}
		returned := result.Record
		returned.Cursor = nil
		if !result.Inserted || canonicalJSON(t, returned) != canonicalJSON(t, stored) || result.Record.Cursor == nil || *result.Record.Cursor != s.Cursor(result.Seq) {
			t.Fatalf("returned %s (inserted %v), stored %s", canonicalJSON(t, returned), result.Inserted, payload)
		}
	}
}

// TestAppendBatchResultsReflectInBatchModeration pins PERF-017: results match
// what the batch stored when later moderation in the batch redacts a record
// or blanks a reply preview, and when it leaves another channel's record or
// a later record alone.
func TestAppendBatchResultsReflectInBatchModeration(t *testing.T) {
	s := fixture(t)
	at := time.Now().UTC()
	target := message("alpha", "target", at)
	reply := message("alpha", "reply", at)
	reply.Author.ID = "replier"
	reply.Reply = &automation.Reply{ParentID: "target", Text: "parent body"}
	otherChannel := message("beta", "target", at)
	deletion := automation.Record{Type: "message_deleted", Channel: target.Channel, TargetMessageID: "target", EventAt: at.Add(time.Second), ReceivedAt: at.Add(time.Second)}
	later := message("alpha", "later", at.Add(2*time.Second))
	results, err := s.AppendBatch(context.Background(), []automation.Record{target, reply, otherChannel, deletion, later})
	if err != nil {
		t.Fatal(err)
	}
	assertReturnedAsStored(t, s, results)
	want := []struct {
		deleted     bool
		text, reply string
	}{{true, "", ""}, {false, "body", ""}, {false, "body", ""}, {false, "", ""}, {false, "body", ""}}
	for i, w := range want {
		r := results[i].Record
		gotReply := ""
		if r.Reply != nil {
			gotReply = r.Reply.Text
		}
		if r.Deleted != w.deleted || r.Text != w.text || gotReply != w.reply {
			t.Errorf("result %d: deleted=%v text=%q reply=%q, want %v %q %q", i, r.Deleted, r.Text, gotReply, w.deleted, w.text, w.reply)
		}
	}
}

// canonicalJSON encodes r the way history stores it, so two records compare
// by their stored form.
func canonicalJSON(t *testing.T, r automation.Record) string {
	t.Helper()
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// TestAppendModerationKindRedactsEarlierMessages pins DATA-007: each
// moderation kind the store handles redacts an earlier message it targets,
// and a moderation action that is not one of them leaves it alone.
func TestAppendModerationKindRedactsEarlierMessages(t *testing.T) {
	channel := automation.Channel{ID: "alpha", Login: "alpha"}
	cases := []struct {
		kind        string
		moderation  automation.Record
		wantDeleted bool
	}{
		{kind: "message_deleted", moderation: automation.Record{TargetMessageID: "earlier"}, wantDeleted: true},
		{kind: "chat_cleared", wantDeleted: true},
		{kind: "user_banned", moderation: automation.Record{TargetUserID: "user"}, wantDeleted: true},
		{kind: "user_timed_out", moderation: automation.Record{TargetUserID: "user"}, wantDeleted: true},
		{kind: "user_messages_cleared", moderation: automation.Record{Author: automation.Author{Login: "viewer"}}, wantDeleted: true},
		{kind: "moderation_action", moderation: automation.Record{TargetUserID: "user"}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			at := time.Now().UTC()
			earlier := message("alpha", "earlier", at)
			earlier.Author.Login = "viewer"
			if _, _, err := s.Append(ctx, earlier); err != nil {
				t.Fatal(err)
			}
			moderation := tc.moderation
			moderation.Type, moderation.Channel = tc.kind, channel
			moderation.EventAt, moderation.ReceivedAt = at.Add(time.Second), at.Add(time.Second)
			if _, _, err := s.Append(ctx, moderation); err != nil {
				t.Fatal(err)
			}
			var deleted bool
			var text string
			if err := s.db.QueryRow("SELECT deleted,json_extract(payload,'$.text') FROM events WHERE message_id='earlier'").Scan(&deleted, &text); err != nil {
				t.Fatal(err)
			}
			wantText := "body"
			if tc.wantDeleted {
				wantText = ""
			}
			if deleted != tc.wantDeleted || text != wantText {
				t.Fatalf("earlier message deleted=%v text=%q, want %v %q", deleted, text, tc.wantDeleted, wantText)
			}
		})
	}
}

func TestRedactionDoesNotMutateCallerReply(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	delParent := automation.Record{Type: "message_deleted", Channel: automation.Channel{ID: "alpha", Login: "alpha"}, TargetMessageID: "p1", EventAt: at, ReceivedAt: at}
	delSelf := automation.Record{Type: "message_deleted", Channel: automation.Channel{ID: "alpha", Login: "alpha"}, TargetMessageID: "m-del", EventAt: at, ReceivedAt: at}
	if _, err := s.AppendBatch(ctx, []automation.Record{delParent, delSelf}); err != nil {
		t.Fatal(err)
	}

	reply1 := &automation.Reply{ParentID: "p1", AuthorLogin: "author", Text: "keep-on-parent-hide"}
	rec1 := message("alpha", "m-reply", at.Add(time.Second))
	rec1.Reply = reply1
	if got, _, err := s.Append(ctx, rec1); err != nil || got.Record.Reply.Text != "" {
		t.Fatalf("Append reply-hidden = %+v, %v", got.Record.Reply, err)
	}
	if reply1.Text != "keep-on-parent-hide" {
		t.Fatalf("Append mutated caller Reply.Text to %q", reply1.Text)
	}

	reply2 := &automation.Reply{ParentID: "other", Text: "keep-on-self-redact"}
	rec2 := message("alpha", "m-del", at.Add(2*time.Second))
	rec2.Reply = reply2
	if got, _, err := s.Append(ctx, rec2); err != nil || !got.Record.Deleted || got.Record.Reply.Text != "" {
		t.Fatalf("Append tombstoned = %+v, %v", got.Record, err)
	}
	if reply2.Text != "keep-on-self-redact" {
		t.Fatalf("Append mutated caller Reply.Text on self-redact to %q", reply2.Text)
	}

	reply3 := &automation.Reply{ParentID: "p1", Text: "keep-on-rollback"}
	rec3 := message("alpha", "m-rollback", at.Add(3*time.Second))
	rec3.Reply = reply3
	invalid := automation.Record{Type: "send_result", Channel: automation.Channel{Login: "alpha"}}
	if _, err := s.AppendBatch(ctx, []automation.Record{rec3, invalid}); err == nil {
		t.Fatal("expected AppendBatch rollback error")
	}
	if reply3.Text != "keep-on-rollback" {
		t.Fatalf("rolled-back AppendBatch mutated caller Reply.Text to %q", reply3.Text)
	}

	reply4 := &automation.Reply{ParentID: "p1", Text: "keep-on-decode"}
	decoded := automation.Record{Text: "body", Reply: reply4}
	protectDecoded(&decoded, true, true)
	if reply4.Text != "keep-on-decode" || decoded.Reply.Text != "" {
		t.Fatalf("protectDecoded mutated caller reply: orig=%q decoded=%q", reply4.Text, decoded.Reply.Text)
	}
}
