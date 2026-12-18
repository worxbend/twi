package sqlite

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// TestSlowConsumerWorkload verifies bounded queue depth, bounded page size,
// snapshot isolation under interleaved writes, and bounded heap/WAL growth
// across one quiet and two busy channels. Wall-clock budgets run only when
// TWI_PERF_BUDGETS=1 is set outside the race detector.
func TestSlowConsumerWorkload(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	for _, c := range []string{"quiet", "busy_a", "busy_b"} {
		if err := s.BeginCapture(ctx, c, "workload", "irc", at); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	const total = 600
	maxQueue, ingest := seedWorkload(t, s, at, total)
	reader, err := OpenContext(t.Context(), s.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	high, err := reader.HighWater(ctx)
	if err != nil {
		t.Fatal(err)
	}
	read, maxPage, interleaved, maxLatency := pageWorkloadWithInterleavedWrites(t, s, reader, high, at)
	finalHigh, err := s.HighWater(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	growth := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	wal := int64(0)
	if info, err := os.Stat(s.path + "-wal"); err == nil {
		wal = info.Size()
	}
	t.Logf("records=%d interleaved=%d heap_growth=%d bytes max_queue=%d max_page=%d WAL=%d bytes ingest=%s max_page_latency=%s", read, interleaved, growth, maxQueue, maxPage, wal, ingest, maxLatency)
	if read != total || maxQueue > 2 || maxPage > 64 || interleaved == 0 || finalHigh != high+interleaved || growth > 64<<20 || wal > 16<<20 {
		t.Fatalf("workload invariant failed: read=%d/%d maxQueue=%d maxPage=%d interleaved=%d finalHigh=%d/%d growth=%d wal=%d", read, total, maxQueue, maxPage, interleaved, finalHigh, high+interleaved, growth, wal)
	}
	if perfBudgets() && !raceEnabled && (ingest > 10*time.Second || maxLatency > 2*time.Second) {
		t.Fatalf("workload wall-clock budget exceeded: ingest=%s maxLatency=%s", ingest, maxLatency)
	}
}

func seedWorkload(t *testing.T, s *Store, at time.Time, total int) (int, time.Duration) {
	t.Helper()
	ctx := context.Background()
	queue := make(chan []automation.Record, 2)
	writerDone := make(chan error, 1)
	maxQueue := 0
	started := time.Now()
	go func() {
		for batch := range queue {
			if _, err := s.AppendBatch(ctx, batch); err != nil {
				writerDone <- err
				return
			}
		}
		writerDone <- nil
	}()
	for start := 0; start < total; start += 100 {
		batch := make([]automation.Record, 100)
		for j := range batch {
			i := start + j
			channel := "busy_a"
			if i%3 == 0 {
				channel = "busy_b"
			}
			batch[j] = message(channel, fmt.Sprint(i), at)
		}
		queue <- batch
		if n := len(queue); n > maxQueue {
			maxQueue = n
		}
	}
	close(queue)
	if err := <-writerDone; err != nil {
		t.Fatal(err)
	}
	return maxQueue, time.Since(started)
}

func pageWorkloadWithInterleavedWrites(t *testing.T, writer, reader *Store, high int64, at time.Time) (int, int, int64, time.Duration) {
	t.Helper()
	ctx := context.Background()
	var maxLatency time.Duration
	var position, interleaved int64
	read, maxPage := 0, 0
	for position < high {
		pageStarted := time.Now()
		rows, next, err := reader.ReadThrough(ctx, history.Query{}, position, high, 64)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) > maxPage {
			maxPage = len(rows)
		}
		read += len(rows)
		if latency := time.Since(pageStarted); latency > maxLatency {
			maxLatency = latency
		}
		position = next
		// Ingest between pages; no held reader transaction may pin WAL or leak into [0, high].
		if _, _, err = writer.Append(ctx, message("busy_a", fmt.Sprintf("follow-%d", position), at.Add(time.Second))); err != nil {
			t.Fatal(err)
		}
		interleaved++
	}
	return read, maxPage, interleaved, maxLatency
}
