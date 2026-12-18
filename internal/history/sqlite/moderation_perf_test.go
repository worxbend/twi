package sqlite

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// TestModerationIsIdempotentOnWrites pins PERF-002: repeating a ban must not
// rewrite rows the first ban already redacted. Every FTS refresh runs from
// the event_search_update trigger on an events UPDATE, so zero UPDATEs also
// means zero FTS churn.
func TestModerationIsIdempotentOnWrites(t *testing.T) {
	const seeded, banned = 1_000, 7
	s := openPerfStore(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(t, s, 0, seeded, at)
	replies := make([]automation.Record, 20)
	for offset := range replies {
		replies[offset] = perfReply(seeded+offset, banned, at)
	}
	if _, err := s.AppendBatch(ctx, replies); err != nil {
		t.Fatal(err)
	}
	countEventUpdates(t, s)
	banAt := at.Add(time.Hour)
	ban := automation.Record{Type: "user_banned", Channel: automation.Channel{ID: perfChannel, Login: perfChannel}, TargetUserID: perfMessage(banned, at).Author.ID, EventAt: banAt, ReceivedAt: banAt}

	if _, _, err := s.Append(ctx, ban); err != nil {
		t.Fatal(err)
	}
	if first := takeEventUpdates(t, s); first == 0 {
		t.Fatal("first ban updated no events rows; the update counter is not live")
	}
	if _, _, err := s.Append(ctx, ban); err != nil {
		t.Fatal(err)
	}
	if again := takeEventUpdates(t, s); again != 0 {
		t.Fatalf("repeated ban rewrote %d already-redacted events rows, want 0", again)
	}
}

// countEventUpdates installs a connection-local trigger that records every
// events UPDATE. The writer pool holds one connection (SetMaxOpenConns(1)),
// so the TEMP objects stay visible to AppendBatch.
func countEventUpdates(t *testing.T, s *Store) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(), `CREATE TEMP TABLE event_updates(seq INTEGER NOT NULL);
 CREATE TEMP TRIGGER count_event_updates AFTER UPDATE ON main.events BEGIN INSERT INTO event_updates VALUES(NEW.seq); END;`)
	if err != nil {
		t.Fatal(err)
	}
}

// takeEventUpdates returns and clears the UPDATE count since the last call.
func takeEventUpdates(t *testing.T, s *Store) int {
	t.Helper()
	ctx := context.Background()
	var updates int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM temp.event_updates").Scan(&updates); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM temp.event_updates"); err != nil {
		t.Fatal(err)
	}
	return updates
}

// TestModerationCostIsIndexed pins PERF-002 and DATA-034: a ban must read
// pages in proportion to the banned user's rows, not the channel's. Banning a
// user with the same rows reads about as many pages at 50k rows as at 5k.
// With TWI_PERF_BUDGETS=1, banning a seeded viewer (100 rows) at 50k rows
// must also commit in under 50 ms.
func TestModerationCostIsIndexed(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 50k rows")
	}
	if raceEnabled {
		t.Skip("seeds 50k rows, which race instrumentation makes slow")
	}
	if !perfBudgets() {
		// Page counts do not depend on host load; only the wall-clock
		// budget needs the test to run alone.
		t.Parallel()
	}
	s := openPerfStore(t)
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(t, s, 0, perfSmallStore, at)
	atSmall := banTargetPages(t, s, perfLargeStore, at)
	seedPerfMessages(t, s, perfSmallStore, perfLargeStore, at)
	atLarge := banTargetPages(t, s, perfLargeStore+2*banTargetRows, at)
	assertPagesDoNotScale(t, "ban", atSmall, atLarge)
	if !perfBudgets() {
		return
	}
	elapsed := timeAppendBatch(t, s, []automation.Record{perfBan(perfMessage(7, at).Author.ID, at)})
	t.Logf("ban at %d rows: %s", perfLargeStore, elapsed)
	if elapsed >= 50*time.Millisecond {
		t.Fatalf("ban at %d rows took %s (want < 50ms)", perfLargeStore, elapsed)
	}
}

// banTargetRows is how many messages the user banTargetPages bans wrote; as
// many viewer replies quote them.
const banTargetRows = 10

// banTargetPages stores banTargetRows messages by a new user and a reply to
// each, using indexes from next onward, then returns the pages one ban of
// that user reads.
func banTargetPages(t *testing.T, s *Store, next int, at time.Time) int {
	t.Helper()
	target := automation.Author{ID: fmt.Sprintf("target%d", next), Login: fmt.Sprintf("target%d", next)}
	rows := make([]automation.Record, 0, 2*banTargetRows)
	for offset := range banTargetRows {
		authored := perfMessage(next+offset, at)
		authored.Author = target
		rows = append(rows, authored, perfReply(next+banTargetRows+offset, next+offset, at))
	}
	appendRecords(t, s, rows)
	return pageReads(t, s, func() { appendRecords(t, s, []automation.Record{perfBan(target.ID, at)}) })
}

// perfBan bans userID in perfChannel an hour after at, after every seeded row.
func perfBan(userID string, at time.Time) automation.Record {
	banAt := at.Add(time.Hour)
	return automation.Record{Type: "user_banned", Channel: automation.Channel{ID: perfChannel, Login: perfChannel}, TargetUserID: userID, EventAt: banAt, ReceivedAt: banAt}
}

// TestModerationStatementsUseIndexes pins the schema 8 plans (PERF-001,
// PERF-002): the statements T-015 left walking the channel through
// event_channel_received now search the indexes named for each.
func TestModerationStatementsUseIndexes(t *testing.T) {
	s := openPerfStore(t)
	byID := moderatedKindsSQL + authorIDPredicate
	byLogin := moderatedKindsSQL + authorLoginPredicate
	tombstones := "INSERT OR IGNORE INTO tombstones(channel,message_id,deleted_at) SELECT channel,message_id,0 FROM events WHERE "
	cases := []struct {
		name    string
		query   string
		indexes []string
	}{
		{"legacy notice count", legacyNoticeErasedSQL, []string{"event_deleted_notice"}},
		{"tombstones by author id", tombstones + byID + " AND message_id<>''", []string{"event_author_id"}},
		{"tombstones by author login", tombstones + byLogin + " AND message_id<>''", []string{"event_author_login"}},
		{"redaction by author id", redactRowsSQL(byID), []string{"event_author_id"}},
		{"redaction by author login", redactRowsSQL(byLogin), []string{"event_author_login"}},
		{"reply previews of a deleted message", replyPreviewsSQL("?"), []string{"event_reply_parent"}},
		{"reply previews of a moderated user", replyPreviewsSQL("SELECT message_id FROM events WHERE " + byID + " AND message_id<>''"), []string{"event_reply_parent", "event_author_id"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := make([]any, strings.Count(tc.query, "?"))
			for index := range args {
				args[index] = "x"
			}
			plan := explainPlan(t, s.db, tc.query, args...)
			for _, index := range tc.indexes {
				if !strings.Contains(plan, index) {
					t.Fatalf("plan does not use %s:\n%s", index, plan)
				}
			}
			assertNoChannelScan(t, s.db, tc.query, args...)
		})
	}
}
