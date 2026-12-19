package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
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

// TestErasedLookupIsIndexed pins the merged tombstone and boundary lookup
// every redactable record runs: each half searches its table's primary key,
// so the cost of appending a record does not grow with stored moderation.
func TestErasedLookupIsIndexed(t *testing.T) {
	s := openPerfStore(t)
	plan := explainPlan(t, s.db, erasedSQL, perfChannel, "id", time.Now().UnixNano(), "author-id", "author-login")
	for _, want := range []string{"SEARCH tombstones USING", "SEARCH moderation_boundaries USING"} {
		if !strings.Contains(plan, want) {
			t.Fatalf("plan does not contain %q:\n%s", want, plan)
		}
	}
	for line := range strings.SplitSeq(plan, "\n") {
		if strings.HasPrefix(line, "SCAN ") && line != "SCAN CONSTANT ROW" {
			t.Fatalf("plan scans a table (%q):\n%s", line, plan)
		}
	}
}

// TestSearchReadsMatchesNewestFirst pins RUN-1 and every search filter
// combination class: newest-first queries walk the FTS5 doclist newest first
// and read events by primary key with no temporary B-tree, and relevance
// queries drive from FTS5 and look up events by primary key (never scanning
// events or running per-row FTS5 probes). Every plan is checked without
// statistics and after ANALYZE.
func TestSearchReadsMatchesNewestFirst(t *testing.T) {
	s := openPerfStore(t)
	now := time.Now().UTC()
	assertSearchPlans(t, s, now)
	seedPerfMessages(t, s, 0, 200, now.Add(-time.Hour))
	if _, err := s.db.ExecContext(context.Background(), "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	assertSearchPlans(t, s, now)
}

func assertSearchPlans(t *testing.T, s *Store, now time.Time) {
	t.Helper()
	since := now.Add(-30 * time.Minute)
	until := now.Add(-5 * time.Minute)
	newestCases := []struct {
		name  string
		query history.SearchQuery
	}{
		{"all channels", history.SearchQuery{Query: "hello", Limit: 100}},
		{"single channel", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Limit: 100}},
		{"channel list", history.SearchQuery{Query: "hello", Channels: []string{perfChannel, "other"}, Limit: 100}},
		{"prefix", history.SearchQuery{Query: "hel", Prefix: true, Limit: 100}},
		{"time-bounded all channels", history.SearchQuery{Query: "hello", Since: since, Until: until, Limit: 100}},
		{"time-bounded single channel", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Since: since, Until: until, Limit: 100}},
		{"time-bounded channel list", history.SearchQuery{Query: "hello", Channels: []string{perfChannel, "other"}, Since: since, Until: until, Limit: 100}},
		{"since only", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Since: since, Limit: 100}},
		{"until only", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Until: until, Limit: 100}},
		{"author-bounded all channels", history.SearchQuery{Query: "hello", Author: "viewer0", Limit: 100}},
		{"author-bounded single channel", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Author: "viewer0", Limit: 100}},
		{"author-bounded channel list", history.SearchQuery{Query: "hello", Channels: []string{perfChannel, "other"}, Author: "viewer0", Limit: 100}},
		{"author and time bounded", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Author: "viewer0", Since: since, Until: until, Prefix: true, Limit: 100}},
	}
	for _, tc := range newestCases {
		query, args := searchQuery(s.schema, tc.query)
		plan := explainPlan(t, s.db, query, args...)
		t.Logf("search newest (%s):\n%s", tc.name, plan)
		lines := strings.Split(plan, "\n")
		if !strings.HasPrefix(lines[0], "SCAN f VIRTUAL TABLE INDEX ") || strings.Contains(lines[0], ":=") || strings.Contains(plan, "USE TEMP B-TREE") {
			t.Fatalf("search newest (%s) does not read the FTS index in order without a temp B-tree:\n%s", tc.name, plan)
		}
		if !strings.Contains(plan, "SEARCH e USING INTEGER PRIMARY KEY") {
			t.Fatalf("search newest (%s) does not read events by primary key:\n%s", tc.name, plan)
		}
	}

	relevanceCases := []struct {
		name  string
		query history.SearchQuery
	}{
		{"all channels", history.SearchQuery{Query: "hello", Order: history.SearchRelevance, Limit: 100}},
		{"prefix", history.SearchQuery{Query: "hel", Prefix: true, Order: history.SearchRelevance, Limit: 100}},
		{"time-bounded single channel", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Since: since, Until: until, Order: history.SearchRelevance, Limit: 100}},
		{"author-bounded single channel", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Author: "viewer0", Order: history.SearchRelevance, Limit: 100}},
		{"author and time bounded", history.SearchQuery{Query: "hello", Channels: []string{perfChannel}, Author: "viewer0", Since: since, Until: until, Prefix: true, Order: history.SearchRelevance, Limit: 100}},
	}
	for _, tc := range relevanceCases {
		query, args := searchQuery(s.schema, tc.query)
		plan := explainPlan(t, s.db, query, args...)
		t.Logf("search relevance (%s):\n%s", tc.name, plan)
		lines := strings.Split(plan, "\n")
		if !strings.HasPrefix(lines[0], "SCAN f VIRTUAL TABLE INDEX ") || strings.Contains(lines[0], ":=") {
			t.Fatalf("search relevance (%s) does not drive from the FTS index:\n%s", tc.name, plan)
		}
		if !strings.Contains(plan, "SEARCH e USING INTEGER PRIMARY KEY") {
			t.Fatalf("search relevance (%s) does not read events by primary key:\n%s", tc.name, plan)
		}
		if strings.Contains(plan, "SCAN e") {
			t.Fatalf("search relevance (%s) scans events:\n%s", tc.name, plan)
		}
	}
}

// TestSearchMatchesLegacyOrder checks Search against the ORDER BY e.seq
// query it replaced: the same newest visible matches, in the same order, cut
// at the limit, from every channel and from a channel list, where moderation
// removed some matches and other messages do not match.
func TestSearchMatchesLegacyOrder(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	batch := make([]automation.Record, 90)
	for i := range batch {
		batch[i] = message(fmt.Sprintf("chan%d", i%3), fmt.Sprint(i), at.Add(time.Duration(i)*time.Millisecond))
		if i%4 == 0 {
			batch[i].Text = "unrelated"
		}
	}
	appendRecords(t, s, batch)
	appendRecords(t, s, []automation.Record{
		{Type: "message_deleted", Channel: batch[85].Channel, TargetMessageID: "85", EventAt: at, ReceivedAt: at},
		{Type: "user_banned", Channel: batch[1].Channel, TargetUserID: "user", EventAt: at.Add(10 * time.Millisecond), ReceivedAt: at},
	})
	for _, channels := range [][]string{nil, {"chan1"}, {"chan0", "chan2"}} {
		for _, limit := range []int{5, 100} {
			q := history.SearchQuery{Query: "body", Channels: channels, Limit: limit}
			got, err := s.Search(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			query, args := searchQuery(s.schema, q)
			if strings.Count(query, " ORDER BY f.rowid DESC ") != 1 {
				t.Fatalf("search query no longer orders by f.rowid:\n%s", query)
			}
			rows, err := s.db.QueryContext(ctx, strings.Replace(query, " ORDER BY f.rowid DESC ", " ORDER BY e.seq DESC ", 1), args...)
			if err != nil {
				t.Fatal(err)
			}
			want, err := decodeEvents(rows, s.uuid, limit)
			rows.Close()
			if err != nil {
				t.Fatal(err)
			}
			if len(want) == 0 || !slices.Equal(seqs(got), seqs(want)) {
				t.Fatalf("search in %v, limit %d = %v; legacy order gives %v", channels, limit, seqs(got), seqs(want))
			}
		}
	}
}

// TestPruneCutoffUsesChannelReceivedIndex pins the idle prune cost:
// pruneCutoffSQL must read event_channel_received per channel, never walk
// the events table, whose rowid order cannot bound received_at. The plan is
// checked as the store runs it, without statistics, and after ANALYZE, which
// without the unary + on seq switches to walking event_channel_seq.
func TestPruneCutoffUsesChannelReceivedIndex(t *testing.T) {
	s := openPerfStore(t)
	now := time.Now()
	assertPruneCutoffPlan(t, s.db, now)
	seedPerfMessages(t, s, 0, 200, now.Add(-time.Hour))
	if _, err := s.db.ExecContext(context.Background(), "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	assertPruneCutoffPlan(t, s.db, now)
}

func assertPruneCutoffPlan(t *testing.T, db *sql.DB, now time.Time) {
	t.Helper()
	plan := explainPlan(t, db, pruneCutoffSQL, now.UnixNano())
	if !strings.Contains(plan, "event_channel_received") {
		t.Fatalf("plan does not use event_channel_received:\n%s", plan)
	}
	for line := range strings.SplitSeq(plan, "\n") {
		if strings.HasPrefix(line, "SCAN events") || strings.HasPrefix(line, "SEARCH events") && !strings.Contains(line, " INDEX ") {
			t.Fatalf("plan walks events without an index (%q):\n%s", line, plan)
		}
	}
}

// TestSessionCountsSearchTheirIntervals pins the cost of `twi history
// sessions`: each interval's message count searches event_channel_received
// between the interval's start and end, so it reads only that interval's
// events. An OR on an open interval's NULL end bound the search below only,
// and every interval walked all later events of its channel. The plan is
// checked without statistics and after ANALYZE, with and without filters.
func TestSessionCountsSearchTheirIntervals(t *testing.T) {
	s := openPerfStore(t)
	now := time.Now()
	assertSessionCountPlans(t, s, now)
	if err := s.BeginCapture(context.Background(), perfChannel, "1000", "irc", now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	seedPerfMessages(t, s, 0, 200, now.Add(-time.Hour))
	if _, err := s.db.ExecContext(context.Background(), "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	assertSessionCountPlans(t, s, now)
}

func assertSessionCountPlans(t *testing.T, s *Store, now time.Time) {
	t.Helper()
	const want = "SEARCH e USING INDEX event_channel_received (channel=? AND received_at>? AND received_at<?)"
	for _, q := range []history.SessionQuery{{Limit: 100}, {Channels: []string{perfChannel}, Since: now, Limit: 100}} {
		query, args := sessionsQuery(s.schema, q)
		if plan := explainPlan(t, s.db, query, args...); !strings.Contains(plan, want) {
			t.Fatalf("sessions %+v: the message count does not search its interval:\n%s", q, plan)
		}
	}
}

// legacyPruneCutoffSQL is the cutoff query pruneCutoffSQL replaced. It walks
// rowids backwards, so only the equivalence test below runs it.
const legacyPruneCutoffSQL = "SELECT COALESCE(MAX(seq),0) FROM events WHERE received_at<?"

// TestPruneCutoffMatchesLegacyCutoff checks that planPrune's age cutoff
// equals the full scan it replaced, and the newest expired sequence, with no,
// half and all events expired in one and five channels. Records are received
// out of sequence order, so the newest expired sequence is not the last one.
func TestPruneCutoffMatchesLegacyCutoff(t *testing.T) {
	const records = 60
	base := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	for _, channels := range []int{1, 5} {
		s := fixture(t)
		ctx := context.Background()
		assertPruneCutoff(t, s, base.Add(time.Hour), 0)
		batch := make([]automation.Record, records)
		for index := range batch {
			channel := fmt.Sprintf("chan%d", index%channels)
			// 7 is coprime with records, so offsets permute [0, records).
			batch[index] = message(channel, fmt.Sprint(index), base.Add(time.Duration(index*7%records)*time.Second))
		}
		results, err := s.AppendBatch(ctx, batch)
		if err != nil {
			t.Fatal(err)
		}
		for _, expired := range []int{0, records / 2, records} {
			t.Run(fmt.Sprintf("%d channels %d expired", channels, expired), func(t *testing.T) {
				cutoff := base.Add(time.Duration(expired) * time.Second)
				var want int64
				for _, result := range results {
					if result.Record.ReceivedAt.Before(cutoff) {
						want = max(want, result.Seq)
					}
				}
				if expired > 0 && want == 0 {
					t.Fatal("no expired record; the fixture is wrong")
				}
				assertPruneCutoff(t, s, cutoff, want)
			})
		}
	}
}

// assertPruneCutoff checks that planPrune, with no byte pressure, and the
// legacy full scan both put the age cutoff at cutoff through want.
func assertPruneCutoff(t *testing.T, s *Store, cutoff time.Time, want int64) {
	t.Helper()
	ctx := context.Background()
	retention := history.Retention{Age: time.Hour, MaxBytes: 1 << 40, Now: cutoff.Add(time.Hour)}
	through, _, err := planPrune(ctx, s.db, retention, 0)
	if err != nil {
		t.Fatal(err)
	}
	var legacy int64
	if err = s.db.QueryRowContext(ctx, legacyPruneCutoffSQL, retention.Cutoff()).Scan(&legacy); err != nil {
		t.Fatal(err)
	}
	if through != want || legacy != want {
		t.Fatalf("cutoff through = %d, legacy full scan = %d, want %d", through, legacy, want)
	}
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
