package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// BenchmarkRecordedWorkload exercises durable three-channel writes followed by
// bounded snapshot pages while the same store receives future records.
func BenchmarkRecordedWorkload(b *testing.B) {
	s, e := OpenWriter(filepath.Join(b.TempDir(), "private", "history.db"))
	if e != nil {
		b.Fatal(e)
	}
	defer s.Close()
	ctx := context.Background()
	at := time.Now().UTC()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := message(fmt.Sprintf("channel%d", i%3), fmt.Sprint(i), at.Add(time.Duration(i)*time.Millisecond))
		if _, _, e = s.Append(ctx, r); e != nil {
			b.Fatal(e)
		}
	}
	b.StopTimer()
	high, e := s.HighWater(ctx)
	if e != nil {
		b.Fatal(e)
	}
	reader, e := Open(s.path)
	if e != nil {
		b.Fatal(e)
	}
	defer reader.Close()
	began := time.Now()
	position := int64(0)
	rowsSeen := 0
	maxPage := 0
	for position < high {
		rows, next, e := reader.ReadThrough(ctx, history.Query{}, position, high, 256)
		if e != nil {
			b.Fatal(e)
		}
		if len(rows) > maxPage {
			maxPage = len(rows)
		}
		rowsSeen += len(rows)
		position = next
		// Simulate processing a page while ingestion continues; new records must not
		// enter the original snapshot. Pages release their SQLite snapshot promptly.
		if _, _, e = s.Append(ctx, message("channel0", fmt.Sprintf("future-%d", position), at.Add(time.Hour))); e != nil {
			b.Fatal(e)
		}
	}
	if rowsSeen != b.N || maxPage > 256 {
		b.Fatal(rowsSeen, maxPage)
	}
	b.ReportMetric(float64(time.Since(began).Microseconds())/1000, "replay-ms")
	b.ReportMetric(float64(maxPage), "max-page")
	bytes, e := storeBytes(s.path)
	if e != nil {
		b.Fatal(e)
	}
	b.ReportMetric(float64(bytes), "store-bytes")
}

const (
	// perfChannel holds every seeded perf row so per-channel scans see them all.
	perfChannel = "perf"
	// perfAuthors spreads seeded rows over enough authors that user moderation
	// touches a realistic share (1/500) of the channel.
	perfAuthors = 500
	// perfBatch is the largest batch AppendBatch accepts.
	perfBatch = 100
)

func perfMessageID(index int) string { return fmt.Sprintf("m%d", index) }

// perfMessage is message() in perfChannel from one of perfAuthors authors,
// one millisecond after the previous index.
func perfMessage(index int, at time.Time) automation.Record {
	r := message(perfChannel, perfMessageID(index), at.Add(time.Duration(index)*time.Millisecond))
	author := index % perfAuthors
	r.Author = automation.Author{ID: fmt.Sprintf("u%d", author), Login: fmt.Sprintf("viewer%d", author)}
	return r
}

// perfReply is perfMessage replying to the message at index parent.
func perfReply(index, parent int, at time.Time) automation.Record {
	r := perfMessage(index, at)
	r.Reply = &automation.Reply{ParentID: perfMessageID(parent), Text: "parent body"}
	return r
}

func openPerfStore(tb testing.TB) *Store {
	tb.Helper()
	s, err := OpenWriter(filepath.Join(tb.TempDir(), "private", "history.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { s.Close() })
	return s
}

// seedPerfMessages appends plain messages with indexes [from, to) through the
// production AppendBatch path, so seeded rows match what capture writes.
func seedPerfMessages(tb testing.TB, s *Store, from, to int, at time.Time) {
	tb.Helper()
	for start := from; start < to; start += perfBatch {
		batch := make([]automation.Record, 0, perfBatch)
		for index := start; index < min(start+perfBatch, to); index++ {
			batch = append(batch, perfMessage(index, at))
		}
		if _, err := s.AppendBatch(context.Background(), batch); err != nil {
			tb.Fatal(err)
		}
	}
}

// perfReplyBatch builds perfBatch replies with indexes from next onward, each
// to an existing message among the first parents indexes.
func perfReplyBatch(next, parents int, at time.Time) []automation.Record {
	batch := make([]automation.Record, perfBatch)
	for offset := range batch {
		batch[offset] = perfReply(next+offset, (next+offset*7919)%parents, at)
	}
	return batch
}

// benchmarkAppendBatch times one 100-record AppendBatch per iteration against
// a channel pre-seeded with 20k messages. Each iteration commits, so the
// store grows by 100 rows per iteration from that starting size.
func benchmarkAppendBatch(b *testing.B, build func(next int, at time.Time) []automation.Record) {
	const seeded = 20_000
	s := openPerfStore(b)
	at := time.Now().UTC().Add(-time.Hour)
	seedPerfMessages(b, s, 0, seeded, at)
	ctx := context.Background()
	next := seeded
	b.ReportAllocs()
	for b.Loop() {
		if _, err := s.AppendBatch(ctx, build(next, at)); err != nil {
			b.Fatal(err)
		}
		next += perfBatch
	}
	b.ReportMetric(float64(next-seeded)/b.Elapsed().Seconds(), "records/s")
}

// BenchmarkAppendBatch100 is the plain-message ingest baseline at 20k rows.
func BenchmarkAppendBatch100(b *testing.B) {
	benchmarkAppendBatch(b, func(next int, at time.Time) []automation.Record {
		batch := make([]automation.Record, perfBatch)
		for offset := range batch {
			batch[offset] = perfMessage(next+offset, at)
		}
		return batch
	})
}

// BenchmarkAppendBatch100Replies pins PERF-001: reply ingest cost at 20k rows.
func BenchmarkAppendBatch100Replies(b *testing.B) {
	benchmarkAppendBatch(b, func(next int, at time.Time) []automation.Record {
		return perfReplyBatch(next, 20_000, at)
	})
}

// BenchmarkAppendBatch100AfterDeletion measures PERF-017: a batch that opens
// with one message deletion, then 99 messages the deletion cannot reach.
func BenchmarkAppendBatch100AfterDeletion(b *testing.B) {
	benchmarkAppendBatch(b, func(next int, at time.Time) []automation.Record {
		channel := automation.Channel{ID: perfChannel, Login: perfChannel}
		batch := make([]automation.Record, perfBatch)
		batch[0] = automation.Record{Type: "message_deleted", ID: fmt.Sprintf("del-%d", next), Channel: channel, TargetMessageID: perfMessageID(next - perfBatch), EventAt: at, ReceivedAt: at}
		for offset := 1; offset < perfBatch; offset++ {
			batch[offset] = perfMessage(next+offset, at)
		}
		return batch
	})
}

// BenchmarkModerationOnLargeChannel measures DATA-034: 100 bans and 100
// message deletions in batches of 10 against 200k messages, half of them
// replies. It reports the p99 AppendBatch latency next to ns/op.
func BenchmarkModerationOnLargeChannel(b *testing.B) {
	const seeded, moderationBatch = 200_000, 10
	s := openPerfStore(b)
	at := time.Now().UTC().Add(-time.Hour)
	ctx := context.Background()
	for start := 0; start < seeded; start += perfBatch {
		batch := make([]automation.Record, perfBatch)
		for offset := range batch {
			if index := start + offset; index%2 == 1 {
				batch[offset] = perfReply(index, index-1, at)
			} else {
				batch[offset] = perfMessage(index, at)
			}
		}
		if _, err := s.AppendBatch(ctx, batch); err != nil {
			b.Fatal(err)
		}
	}
	var latencies []time.Duration
	round := 0
	for b.Loop() {
		moderatedAt := at.Add(time.Duration(seeded+round) * time.Millisecond)
		for start := 0; start < 200; start += moderationBatch {
			batch := make([]automation.Record, moderationBatch)
			for offset := range batch {
				batch[offset] = perfModeration(round, start+offset, moderatedAt)
			}
			began := time.Now()
			if _, err := s.AppendBatch(ctx, batch); err != nil {
				b.Fatal(err)
			}
			latencies = append(latencies, time.Since(began))
		}
		round++
	}
	slices.Sort(latencies)
	b.ReportMetric(float64(latencies[len(latencies)*99/100].Microseconds())/1000, "p99-batch-ms")
}

// perfModeration returns the index-th of 200 moderation records in a round:
// the first 100 ban distinct users, the rest delete distinct seeded messages.
func perfModeration(round, index int, at time.Time) automation.Record {
	channel := automation.Channel{ID: perfChannel, Login: perfChannel}
	id := fmt.Sprintf("mod-%d-%d", round, index)
	if index < 100 {
		return automation.Record{Type: "user_banned", ID: id, Channel: channel, TargetUserID: fmt.Sprintf("u%d", (round*100+index)%perfAuthors), EventAt: at, ReceivedAt: at}
	}
	return automation.Record{Type: "message_deleted", ID: id, Channel: channel, TargetMessageID: perfMessageID(round*100 + index), EventAt: at, ReceivedAt: at}
}
