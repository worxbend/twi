package history

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// TestReplyIngestDoesNotScaleWithStoreSize pins PERF-001: one 100-reply batch
// must cost about the same at 50k rows as at 5k rows.
func TestReplyIngestDoesNotScaleWithStoreSize(t *testing.T) {
	t.Skip("enabled by T-015")
	if testing.Short() {
		t.Skip("wall-clock scaling test; seeds 50k rows")
	}
	const small, large = 5_000, 50_000
	s := openPerfStore(t)
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(t, s, 0, small, at)
	atSmall := timeAppendBatch(t, s, perfReplyBatch(large, small, at))
	seedPerfMessages(t, s, small, large, at)
	atLarge := timeAppendBatch(t, s, perfReplyBatch(large+perfBatch, large, at))
	t.Logf("100-reply batch: %s at %d rows, %s at %d rows", atSmall, small, atLarge, large)
	if ratio := float64(atLarge) / float64(atSmall); ratio >= 3 {
		t.Fatalf("reply batch grows with store size: ratio %.2f (want < 3)", ratio)
	}
	if atLarge >= 250*time.Millisecond {
		t.Fatalf("100-reply batch at %d rows took %s (want < 250ms)", large, atLarge)
	}
}

func timeAppendBatch(t *testing.T, s *Store, batch []automation.Record) time.Duration {
	t.Helper()
	began := time.Now()
	if _, err := s.AppendBatch(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	return time.Since(began)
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
