package history

import (
	"context"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// TestModerationIsIdempotentOnWrites pins PERF-002: repeating a ban must not
// rewrite rows the first ban already redacted. Every FTS refresh runs from
// the event_search_update trigger on an events UPDATE, so zero UPDATEs also
// means zero FTS churn.
func TestModerationIsIdempotentOnWrites(t *testing.T) {
	t.Skip("enabled by T-015")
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
	t.Skip("enabled by T-017")
	if testing.Short() {
		t.Skip("wall-clock moderation test; seeds 50k rows")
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
