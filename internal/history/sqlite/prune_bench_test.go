package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// pruneIdleRows and pruneIdleChannels size BenchmarkPruneIdle's store.
const pruneIdleRows, pruneIdleChannels = 200_000, 8

// BenchmarkPruneIdle times the prune `twi record` runs every few seconds
// while it holds the write mutex, when nothing has expired, against 200k
// messages over several channels. Its cost must not grow with the store.
func BenchmarkPruneIdle(b *testing.B) {
	s := openPerfStore(b)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	for start := 0; start < pruneIdleRows; start += perfBatch {
		batch := make([]automation.Record, perfBatch)
		for offset := range batch {
			index := start + offset
			r := perfMessage(index, at)
			channel := fmt.Sprintf("channel%d", index%pruneIdleChannels)
			r.Channel = automation.Channel{ID: channel, Login: channel}
			batch[offset] = r
		}
		if _, err := s.AppendBatch(ctx, batch); err != nil {
			b.Fatal(err)
		}
	}
	retention := history.Retention{Age: history.DefaultRetentionAge, MaxBytes: 1 << 40}
	b.ReportAllocs()
	for b.Loop() {
		report, err := s.Prune(ctx, retention, false)
		if err != nil {
			b.Fatal(err)
		}
		if report.Records != 0 {
			b.Fatalf("idle prune removed %d records", report.Records)
		}
	}
}
