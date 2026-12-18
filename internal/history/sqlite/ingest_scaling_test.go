package sqlite

import (
	"context"
	"math"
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
	if !perfBudgets() {
		// Page counts do not depend on host load; only the wall-clock
		// budget needs the test to run alone.
		t.Parallel()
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
	cases := []struct {
		name  string
		query string
		args  []any
	}{
		{name: "reply parent state", query: replyParentStateSQL, args: []any{"perf", "m1"}},
		{name: "channel has boundary", query: channelHasBoundarySQL, args: []any{"perf"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertNoChannelScan(t, s.db, tc.query, tc.args...)
		})
	}
}

// TestBatchRefreshesLegacyNoticeFact pins the batchFacts invalidation: once a
// record in a batch erases a legacy notice, later replies to an unseen parent
// in the same batch must lose their parent preview, as they would in a batch
// of their own.
func TestBatchRefreshesLegacyNoticeFact(t *testing.T) {
	at := time.Now().UTC()
	delSub := automation.Record{
		Type:            "message_deleted",
		Channel:         automation.Channel{ID: "alpha", Login: "alpha"},
		TargetMessageID: "sub",
		EventAt:         at,
		ReceivedAt:      at,
	}
	cases := []struct {
		name  string
		setup []automation.Record
		erase automation.Record
	}{
		{
			name:  "deleted legacy notice stored mid-batch",
			setup: []automation.Record{delSub},
			erase: legacyNotice("sub", at.Add(-time.Second)),
		},
		{
			name:  "moderation erases a stored legacy notice mid-batch",
			setup: []automation.Record{legacyNotice("sub", at.Add(-time.Second))},
			erase: delSub,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			if _, err := s.AppendBatch(ctx, tc.setup); err != nil {
				t.Fatal(err)
			}
			results, err := s.AppendBatch(ctx, []automation.Record{replyTo("unseen", "before", at), tc.erase, replyTo("unseen", "after", at)})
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
