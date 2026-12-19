package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// crashAfterOutput exits the process as soon as its writes-th write
// succeeds: after a page went out and before its checkpoint.
type crashAfterOutput struct{ writes int }

func (c *crashAfterOutput) Write(b []byte) (int, error) {
	n, err := os.Stdout.Write(b)
	if c.writes--; err == nil && c.writes == 0 {
		os.Exit(23)
	}
	return n, err
}

func TestHistoryOutputCrashHelper(t *testing.T) {
	path := os.Getenv("TWI_HISTORY_CRASH_PATH")
	if path == "" {
		return
	}
	o := historyOptions(path)
	o.cursorFile = os.Getenv("TWI_HISTORY_CRASH_CURSOR")
	o.allowPartial = true
	sqliteHistory.consumeHistory(context.Background(), o, time.Now().UTC(), &crashAfterOutput{writes: 2}, os.Stderr)
	t.Fatal("consumer failed to emit")
}

// TestOutputBeforeCheckpointCrashReplaysDuplicate: a crash after the second
// page went out and before its checkpoint repeats that page on the next
// run, and no more than that page.
func TestOutputBeforeCheckpointCrashReplaysDuplicate(t *testing.T) {
	const records = 600
	path, _, at := historyFixture(t, records)
	cursor := filepath.Join(t.TempDir(), "cursor")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHistoryOutputCrashHelper$")
	cmd.Env = append(os.Environ(), "TWI_HISTORY_CRASH_PATH="+path, "TWI_HISTORY_CRASH_CURSOR="+cursor)
	emitted, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 23 {
		t.Fatalf("child exit %v, output %s", err, emitted)
	}
	first := recordIDs(t, emitted)
	if len(first) != 2*historyPageSize {
		t.Fatalf("child wrote %d records before the crash, want two pages", len(first))
	}
	if cp, err := history.ReadCheckpoint(cursor); err != nil || cp.Position != historyPageSize {
		t.Fatalf("cursor file = %+v, %v; want the first page's end, %d", cp, err, historyPageSize)
	}
	o := historyOptions(path)
	o.cursorFile = cursor
	o.allowPartial = true
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != 0 {
		t.Fatal(code, diagnostics.String())
	}
	again := recordIDs(t, out.Bytes())
	if len(again) != records-historyPageSize || again[0] != first[historyPageSize] {
		t.Fatalf("rerun wrote %d records from ID %q, want %d from %q", len(again), again[0], records-historyPageSize, first[historyPageSize])
	}
	repeated := 0
	for _, id := range again {
		if slices.Contains(first, id) {
			repeated++
		}
	}
	if repeated != historyPageSize {
		t.Fatalf("rerun repeated %d records, want the one page the crash left unrecorded", repeated)
	}
	if cp, err := history.ReadCheckpoint(cursor); err != nil || cp.Position != records {
		t.Fatal(cp, err)
	}
}

// recordIDs is the IDs of the JSONL records in out, which must hold whole
// lines only.
func recordIDs(t *testing.T, out []byte) []string {
	t.Helper()
	var ids []string
	for line := range bytes.Lines(out) {
		var r automation.Record
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("record %d: %v in %q", len(ids), err, line)
		}
		ids = append(ids, r.ID)
	}
	return ids
}
