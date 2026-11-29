package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// cursorFileFingerprint is the selection fingerprint of channels [alpha],
// time field event and events messages, as cursor files written before the
// fingerprint left the cli store it (ADR 0008: existing files stay valid).
const cursorFileFingerprint = "66b557b06c8d9fd318fadebf1517e961ad833e2b61e4379005d1edda5f68dd6e"

func readCursorFile(t *testing.T, path string) history.Checkpoint {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cp history.Checkpoint
	if err = json.Unmarshal(b, &cp); err != nil {
		t.Fatal(err)
	}
	return cp
}

func TestHistoryCursorFileKeepsFingerprintAndSelector(t *testing.T) {
	t.Parallel()
	path, s, at := historyFixture(t, 3)
	o := historyOptions(path)
	o.cursorFile = filepath.Join(t.TempDir(), "cursor")
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitOK {
		t.Fatal(code, diagnostics.String())
	}
	cp := readCursorFile(t, o.cursorFile)
	want := history.Checkpoint{SchemaVersion: 1, UUID: s.UUID(), Position: 3, Fingerprint: cursorFileFingerprint,
		Selection: `{"Since":"","Until":"","Offset":"beginning","Last":0}`}
	if cp != want {
		t.Fatalf("cursor file = %+v, want %+v", cp, want)
	}
}

func TestHistoryCursorFileRejectsAnotherSelection(t *testing.T) {
	t.Parallel()
	path, _, at := historyFixture(t, 3)
	cursor := filepath.Join(t.TempDir(), "cursor")
	first := historyOptions(path)
	first.cursorFile = cursor
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), first, at, &out, &diagnostics); code != exitOK {
		t.Fatal(code, diagnostics.String())
	}
	otherEvents := first
	otherEvents.events = "all"
	otherSelector := first
	otherSelector.offset = ""
	otherSelector.last = 2
	for name, o := range map[string]consumeOptions{"fingerprint": otherEvents, "selector": otherSelector} {
		t.Run(name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitCoverage || out.Len() != 0 {
				t.Fatal(code, out.String(), diagnostics.String())
			}
			if !strings.Contains(diagnostics.String(), "cursor_expired") {
				t.Fatal(diagnostics.String())
			}
		})
	}
}

func TestHistoryCursorFileRejectsNegativePosition(t *testing.T) {
	t.Parallel()
	path, s, at := historyFixture(t, 3)
	o := historyOptions(path)
	o.cursorFile = filepath.Join(t.TempDir(), "cursor")
	cp := history.Checkpoint{SchemaVersion: 1, UUID: s.UUID(), Position: -1, Fingerprint: cursorFileFingerprint}
	if err := history.WriteCheckpoint(o.cursorFile, cp); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitCoverage || out.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
}

func TestHistoryAfterRejectsForeignCursor(t *testing.T) {
	t.Parallel()
	path, _, at := historyFixture(t, 3)
	o := historyOptions(path)
	o.offset = ""
	o.after = "MDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDA6MQ"
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitCoverage || out.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
	if !strings.Contains(diagnostics.String(), "cursor_expired") {
		t.Fatal(diagnostics.String())
	}
}

func TestHistoryOffsetEndCheckpointsHighWaterWithoutOutput(t *testing.T) {
	t.Parallel()
	path, _, at := historyFixture(t, 5)
	o := historyOptions(path)
	o.offset = "end"
	o.cursorFile = filepath.Join(t.TempDir(), "cursor")
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitOK || out.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
	if cp := readCursorFile(t, o.cursorFile); cp.Position != 5 {
		t.Fatalf("position = %d, want the high-water mark 5", cp.Position)
	}
}

func TestHistoryTailShortOfLastWarnsOnlyWhenPartial(t *testing.T) {
	t.Parallel()
	path, _, at := historyFixture(t, 2)
	o := historyOptions(path)
	o.offset = ""
	o.last = 5
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitCoverage || out.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
	o.allowPartial = true
	diagnostics.Reset()
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitOK {
		t.Fatal(code, diagnostics.String())
	}
	if got := strings.Count(out.String(), "\n"); got != 2 {
		t.Fatalf("got %d rows", got)
	}
	if !strings.Contains(diagnostics.String(), "history_incomplete: history_incomplete: #alpha has 2 of 5 requested messages") {
		t.Fatal(diagnostics.String())
	}
}

func TestHistoryEventTimeSinceNotesCoverageUnlessQuiet(t *testing.T) {
	t.Parallel()
	path, _, at := historyFixture(t, 1)
	o := historyOptions(path)
	o.since = at.Add(-time.Hour).Format(time.RFC3339Nano)
	o.allowPartial = true
	for _, quiet := range []bool{false, true} {
		o.quiet = quiet
		var out, diagnostics bytes.Buffer
		if code := sqliteHistory.consumeHistory(context.Background(), o, at, &out, &diagnostics); code != exitOK {
			t.Fatal(code, diagnostics.String())
		}
		if got := strings.Contains(diagnostics.String(), "event_time_coverage"); got == quiet {
			t.Fatalf("quiet=%v diagnostics=%q", quiet, diagnostics.String())
		}
	}
}
