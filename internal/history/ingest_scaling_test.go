package history

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// TestReplyIngestDoesNotScaleWithStoreSize pins PERF-001: one 100-reply batch
// must read about as many pages at 50k rows as at 5k rows. A per-reply or
// per-batch channel walk reads pages in proportion to the store. With
// TWI_PERF_BUDGETS=1 the batch at 50k rows must also commit in under 250 ms.
func TestReplyIngestDoesNotScaleWithStoreSize(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 50k rows")
	}
	if raceEnabled {
		t.Skip("seeds 50k rows, which race instrumentation makes slow")
	}
	s := openPerfStore(t)
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(t, s, 0, perfSmallStore, at)
	atSmall := pageReads(t, s, func() { appendRecords(t, s, perfReplyBatch(perfLargeStore, perfSmallStore, at)) })
	seedPerfMessages(t, s, perfSmallStore, perfLargeStore, at)
	next := perfLargeStore + perfBatch
	atLarge := pageReads(t, s, func() { appendRecords(t, s, perfReplyBatch(next, perfLargeStore, at)) })
	assertPagesDoNotScale(t, "100-reply batch", atSmall, atLarge)
	if !perfBudgets() {
		return
	}
	elapsed := fastestReplyBatch(t, s, next+perfBatch, perfLargeStore, at)
	t.Logf("100-reply batch at %d rows: %s", perfLargeStore, elapsed)
	if elapsed >= 250*time.Millisecond {
		t.Fatalf("100-reply batch at %d rows took %s (want < 250ms)", perfLargeStore, elapsed)
	}
}

// replyBatchSamples is how many reply batches fastestReplyBatch times. The
// minimum filters scheduler noise on a shared host; 300 extra rows do not
// change the store size class being measured.
const replyBatchSamples = 3

// fastestReplyBatch commits replyBatchSamples reply batches with indexes from
// next onward, each replying among the first parents messages, and returns
// the fastest commit.
func fastestReplyBatch(t *testing.T, s *Store, next, parents int, at time.Time) time.Duration {
	t.Helper()
	fastest := time.Duration(math.MaxInt64)
	for sample := range replyBatchSamples {
		fastest = min(fastest, timeAppendBatch(t, s, perfReplyBatch(next+sample*perfBatch, parents, at)))
	}
	return fastest
}

func timeAppendBatch(t *testing.T, s *Store, batch []automation.Record) time.Duration {
	t.Helper()
	began := time.Now()
	appendRecords(t, s, batch)
	return time.Since(began)
}

func appendRecords(t *testing.T, s *Store, batch []automation.Record) {
	t.Helper()
	if _, err := s.AppendBatch(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
}

// TestPerReplyLookupsDoNotScanChannel pins PERF-001 step 5 for the events
// statements every reply runs. TestModerationStatementsUseIndexes pins the
// once-per-batch legacy-notice count.
func TestPerReplyLookupsDoNotScanChannel(t *testing.T) {
	s := openPerfStore(t)
	for name, query := range map[string]string{
		"reply parent deleted":         replyParentDeletedSQL,
		"reply parent behind boundary": replyParentBoundarySQL,
	} {
		t.Run(name, func(t *testing.T) {
			assertNoChannelScan(t, s.db, query, "perf", "m1", "perf", "m1")
		})
	}
}

// TestBatchRefreshesLegacyNoticeFact pins the batchFacts invalidation: once a
// record in a batch erases a legacy notice, later replies in the same batch
// must lose their parent preview, as they would in a batch of their own.
func TestBatchRefreshesLegacyNoticeFact(t *testing.T) {
	at := time.Now().UTC()
	cases := []struct {
		name  string
		setup []automation.Record
		erase automation.Record
	}{
		{
			name:  "deleted legacy notice stored mid-batch",
			setup: []automation.Record{{Type: "user_banned", Channel: automation.Channel{ID: "alpha", Login: "alpha"}, TargetUserID: "noticer", EventAt: at, ReceivedAt: at}},
			erase: legacyNotice("", at.Add(-time.Second)),
		},
		{
			name:  "moderation erases a stored legacy notice mid-batch",
			setup: []automation.Record{legacyNotice("sub", at.Add(-time.Second))},
			erase: automation.Record{Type: "user_banned", Channel: automation.Channel{ID: "alpha", Login: "alpha"}, TargetUserID: "noticer", EventAt: at, ReceivedAt: at},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			if _, err := s.AppendBatch(ctx, append([]automation.Record{message("alpha", "parent", at.Add(-time.Minute))}, tc.setup...)); err != nil {
				t.Fatal(err)
			}
			results, err := s.AppendBatch(ctx, []automation.Record{replyTo("parent", "before", at), tc.erase, replyTo("parent", "after", at)})
			if err != nil {
				t.Fatal(err)
			}
			if got := results[0].Record.Reply.Text; got != "parent body" {
				t.Fatalf("reply before the erasure has preview %q, want it kept", got)
			}
			if got := results[2].Record.Reply.Text; got != "" {
				t.Fatalf("reply after the erasure has preview %q, want it redacted", got)
			}
		})
	}
}

// legacyNotice is a user notice in alpha by noticer whose message_id is a
// legacy identity (empty or a notice subtype).
func legacyNotice(id string, at time.Time) automation.Record {
	r := message("alpha", id, at)
	r.Type = "user_notice"
	r.Author = automation.Author{ID: "noticer"}
	return r
}

// replyTo is a reply in alpha from replier to the message parentID.
func replyTo(parentID, id string, at time.Time) automation.Record {
	r := message("alpha", id, at)
	r.Author = automation.Author{ID: "replier"}
	r.Reply = &automation.Reply{ParentID: parentID, Text: "parent body"}
	return r
}

// TestAttachmentSurvivesBurst pins PERF-015: an interactive Attachment must
// absorb 2,000 records at about 2,000/s into a 50k-row store (10% replies,
// 1% moderation) without overflowing and ending capture. T-098 moves this
// test with the recorder to internal/capture/burst_test.go.
func TestAttachmentSurvivesBurst(t *testing.T) {
	t.Skip("enabled by T-098")
	if testing.Short() {
		t.Skip("wall-clock burst test; seeds 50k rows")
	}
	const seeded, burst, perTick = 50_000, 2_000, 20
	path := filepath.Join(t.TempDir(), "private", "history.db")
	at := time.Now().UTC().Add(-time.Hour)
	seedClosedStore(t, path, seeded, at)

	ctx := context.Background()
	a, err := OpenAttachment(ctx, path, []string{perfChannel}, "irc")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Ready(ctx, perfChannel, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for start := 0; start < burst; start += perTick {
		<-ticker.C
		for index := seeded + start; index < seeded+start+perTick; index++ {
			if err = a.Submit(burstRecord(index, seeded, at)); err != nil {
				a.Close()
				t.Fatalf("record %d of %d rejected, capture ended: %v", index-seeded, burst, err)
			}
		}
	}
	if err = a.Close(); err != nil {
		t.Fatalf("attachment ended with %v after the burst", err)
	}
}

// seedClosedStore writes count plain messages and closes the writer so an
// Attachment can take the writer lock.
func seedClosedStore(t *testing.T, path string, count int, at time.Time) {
	t.Helper()
	s, err := OpenWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	seedPerfMessages(t, s, 0, count, at)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
}

// burstRecord mixes 1% message deletions and 10% replies into plain traffic,
// all aimed at the first seeded messages.
func burstRecord(index, seeded int, at time.Time) automation.Record {
	switch {
	case index%100 == 0:
		recordAt := at.Add(time.Duration(index) * time.Millisecond)
		return automation.Record{Type: "message_deleted", ID: fmt.Sprintf("del-%d", index), Channel: automation.Channel{ID: perfChannel, Login: perfChannel}, TargetMessageID: perfMessageID(index % seeded), EventAt: recordAt, ReceivedAt: recordAt}
	case index%10 == 0:
		return perfReply(index, (index*7919)%seeded, at)
	default:
		return perfMessage(index, at)
	}
}
