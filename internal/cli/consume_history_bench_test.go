package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// benchReplayRecords is the message count of the store
// BenchmarkHistoryCursorFileReplay replays: eight pages.
const benchReplayRecords = 2000

// seedReplayBench writes a store of benchReplayRecords messages in alpha
// in a private directory under dir, in batches of 100, and returns its path
// and a time inside its capture.
func seedReplayBench(b *testing.B, dir string) (string, time.Time) {
	b.Helper()
	path := filepath.Join(dir, "private", "history.db")
	s, err := sqlite.OpenWriterContext(b.Context(), path)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	at := time.Now().UTC()
	if err = s.BeginCapture(b.Context(), "alpha", "session", "irc", at.Add(-time.Minute)); err != nil {
		b.Fatal(err)
	}
	for start := 0; start < benchReplayRecords; start += 100 {
		batch := make([]automation.Record, 100)
		for i := range batch {
			batch[i] = automation.Record{Type: "message", ID: fmt.Sprint(start + i), Channel: automation.Channel{ID: "1", Login: "alpha"},
				Author: automation.Author{ID: "2", Login: "viewer"}, Text: "an ordinary chat message", EventAt: at, ReceivedAt: at}
		}
		if _, err = s.AppendBatch(b.Context(), batch); err != nil {
			b.Fatal(err)
		}
	}
	if err = s.Heartbeat(b.Context(), "session", time.Now().UTC()); err != nil {
		b.Fatal(err)
	}
	return path, at
}

// BenchmarkHistoryCursorFileReplay replays the whole store with a new
// cursor file each op, as `twi consume --offset beginning --cursor-file`
// does, through a context-bound stdout as runConsume sets up. The cursor
// file's directory is the benchmark's temporary directory, so TMPDIR picks
// the filesystem whose fsync it pays.
func BenchmarkHistoryCursorFileReplay(b *testing.B) {
	dir := b.TempDir()
	path, at := seedReplayBench(b, dir)
	o := historyOptions(path)
	o.allowPartial = true
	o.cursorFile = filepath.Join(dir, "cursor")
	stdout, _ := dataflags.Streams(b.Context(), io.Discard, io.Discard)
	for b.Loop() {
		if err := os.Remove(o.cursorFile); err != nil && !os.IsNotExist(err) {
			b.Fatal(err)
		}
		var diagnostics bytes.Buffer
		if code := sqliteHistory.consumeHistory(b.Context(), o, at, stdout, &diagnostics); code != exitOK {
			b.Fatal(code, diagnostics.String())
		}
	}
	b.ReportMetric(float64(benchReplayRecords*b.N)/b.Elapsed().Seconds(), "records/s")
}
