package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// identityLookup is one store statement that looks events up by message_id.
// sources are Go source fragments that must appear in the package, so the
// copied SQL cannot drift from what the store executes.
type identityLookup struct {
	name    string
	sql     string
	sources []string
}

// identityLookups lists the message_id lookups on events in their indexed
// form. EXPLAIN plans depend only on WHERE, so UPDATE statements carry a
// minimal SET clause.
var identityLookups = []identityLookup{
	{
		name:    "message deletion tombstones",
		sql:     "INSERT OR IGNORE INTO tombstones(channel,message_id,deleted_at) SELECT channel,message_id,0 FROM events WHERE channel=? AND kind IN ('message','user_notice') AND message_id=? AND message_id<>''",
		sources: []string{`predicate += " AND message_id=?`, `" FROM events WHERE "+predicate+" AND message_id<>''"`},
	},
	{
		name:    "reply parent state",
		sql:     "SELECT COUNT(*),COALESCE(MAX(deleted),0) FROM events WHERE channel=? AND message_id=? AND message_id<>''",
		sources: []string{"SELECT COUNT(*),COALESCE(MAX(deleted),0) FROM events WHERE channel=? AND message_id=? AND message_id<>''"},
	},
	{
		name:    "message deletion redaction",
		sql:     "UPDATE events SET deleted=1 WHERE channel=? AND kind IN ('message','user_notice') AND message_id=? AND message_id<>'' AND deleted=0",
		sources: []string{`predicate += " AND message_id=? AND message_id<>''"`},
	},
}

// TestMessageIDLookupsUseIdentityIndex pins PERF-031: every message_id lookup
// on events must use the partial unique index event_message_identity instead
// of walking the channel through event_channel_received.
func TestMessageIDLookupsUseIdentityIndex(t *testing.T) {
	s := openPerfStore(t)
	source := packageSource(t)
	for _, lookup := range identityLookups {
		t.Run(lookup.name, func(t *testing.T) {
			for _, fragment := range lookup.sources {
				if !strings.Contains(source, fragment) {
					t.Fatalf("store no longer contains %q; update this lookup to the executed SQL", fragment)
				}
			}
			args := make([]any, strings.Count(lookup.sql, "?"))
			for index := range args {
				args[index] = "x"
			}
			if plan := explainPlan(t, s.db, lookup.sql, args...); !strings.Contains(plan, "event_message_identity") {
				t.Fatalf("plan does not use event_message_identity:\n%s", plan)
			}
		})
	}
}

// TestErasedNoticeLookupUsesDeletedNoticeIndex pins the user notice check in
// appendRecord to schema 8's event_deleted_notice partial index, so appending
// a notice reads only the channel's deleted notices.
func TestErasedNoticeLookupUsesDeletedNoticeIndex(t *testing.T) {
	s := openPerfStore(t)
	args := []any{perfChannel, time.Now().UnixNano(), "author-id", "author-login"}
	if plan := explainPlan(t, s.db, erasedNoticeSQL, args...); !strings.Contains(plan, "event_deleted_notice") {
		t.Fatalf("plan does not use event_deleted_notice:\n%s", plan)
	}
	assertNoChannelScan(t, s.db, erasedNoticeSQL, args...)
}

// TestReplyWithEmptyParentKeepsLegacyRedaction pins PERF-031 step 4. An empty
// reply-parent-msg-id tag reaches the store as ParentID "". Such a reply keeps
// the pre-index lookups, which match stored rows whose message_id is also "".
func TestReplyWithEmptyParentKeepsLegacyRedaction(t *testing.T) {
	cases := []struct {
		name       string
		bannedUser string
		wantText   string
	}{
		{name: "deleted empty-id row redacts the preview", bannedUser: "user", wantText: ""},
		{name: "live empty-id row keeps the preview despite a boundary", bannedUser: "other", wantText: "parent body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			at := time.Now().UTC()
			parent := message("alpha", "", at)
			if _, _, err := s.Append(ctx, parent); err != nil {
				t.Fatal(err)
			}
			ban := automation.Record{Type: "user_banned", Channel: parent.Channel, TargetUserID: tc.bannedUser, ReceivedAt: at}
			if _, _, err := s.Append(ctx, ban); err != nil {
				t.Fatal(err)
			}
			reply := message("alpha", "reply", at.Add(time.Second))
			reply.Author.ID = "replier"
			reply.Reply = &automation.Reply{ParentID: "", Text: "parent body"}
			got, _, err := s.Append(ctx, reply)
			if err != nil {
				t.Fatal(err)
			}
			if got.Record.Reply.Text != tc.wantText {
				t.Fatalf("reply preview = %q, want %q", got.Record.Reply.Text, tc.wantText)
			}
		})
	}
}

func TestLiveReplyParentRetainsPreviewWithDeletedLegacyNotice(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	notice := message("alpha", "sub", at)
	notice.Type = "user_notice"
	notice.SystemText = "system body"
	delNotice := automation.Record{
		Type:            "message_deleted",
		Channel:         notice.Channel,
		TargetMessageID: "sub",
		EventAt:         at,
		ReceivedAt:      at,
	}
	liveParent := message("alpha", "live-parent", at.Add(time.Second))
	for _, rec := range []automation.Record{notice, delNotice, liveParent} {
		if _, _, err := s.Append(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}

	liveReply := message("alpha", "reply-live", at.Add(2*time.Second))
	liveReply.Author.ID = "replier"
	liveReply.Reply = &automation.Reply{ParentID: "live-parent", Text: "live preview"}
	gotLive, _, err := s.Append(ctx, liveReply)
	if err != nil {
		t.Fatal(err)
	}
	if gotLive.Record.Reply.Text != "live preview" {
		t.Fatalf("live parent reply preview = %q, want %q", gotLive.Record.Reply.Text, "live preview")
	}
	var storedPreview string
	if err := s.db.QueryRow("SELECT COALESCE(json_extract(payload,'$.reply.text'),'') FROM events WHERE seq=?", gotLive.Seq).Scan(&storedPreview); err != nil {
		t.Fatal(err)
	}
	if storedPreview != "live preview" {
		t.Fatalf("stored live parent reply preview = %q, want %q", storedPreview, "live preview")
	}

	unseenReply := message("alpha", "reply-unseen", at.Add(3*time.Second))
	unseenReply.Author.ID = "replier"
	unseenReply.Reply = &automation.Reply{ParentID: "unseen-parent", Text: "unknown preview"}
	gotUnseen, _, err := s.Append(ctx, unseenReply)
	if err != nil {
		t.Fatal(err)
	}
	if gotUnseen.Record.Reply.Text != "" {
		t.Fatalf("unseen parent reply preview = %q, want empty", gotUnseen.Record.Reply.Text)
	}
}

// explainPlan returns the EXPLAIN QUERY PLAN detail lines of query.
func explainPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, detail)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(details, "\n")
}

// assertNoChannelScan fails when query's plan walks a channel through
// event_channel_received instead of a narrower index.
func assertNoChannelScan(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if plan := explainPlan(t, db, query, args...); strings.Contains(plan, "event_channel_received") {
		t.Fatalf("plan scans the channel through event_channel_received:\n%s", plan)
	}
}

// packageSource concatenates the package's non-test Go files.
func packageSource(t *testing.T) string {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var source strings.Builder
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		source.Write(content)
	}
	return source.String()
}
