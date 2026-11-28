package history

import (
	"context"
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

// TestModerationCostIsIndexed pins PERF-002 and DATA-034: one ban against a
// 50k-row channel must commit in under 50 ms.
func TestModerationCostIsIndexed(t *testing.T) {
	if testing.Short() {
		t.Skip("wall-clock moderation test; seeds 50k rows")
	}
	if raceEnabled {
		t.Skip("wall-clock moderation test; race instrumentation distorts SQLite timings")
	}
	const seeded = 50_000
	s := openPerfStore(t)
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(t, s, 0, seeded, at)
	banAt := at.Add(time.Hour)
	ban := automation.Record{Type: "user_banned", Channel: automation.Channel{ID: perfChannel, Login: perfChannel}, TargetUserID: perfMessage(7, at).Author.ID, EventAt: banAt, ReceivedAt: banAt}
	elapsed := timeAppendBatch(t, s, []automation.Record{ban})
	t.Logf("ban at %d rows: %s", seeded, elapsed)
	if elapsed >= 50*time.Millisecond {
		t.Fatalf("ban at %d rows took %s (want < 50ms)", seeded, elapsed)
	}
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
