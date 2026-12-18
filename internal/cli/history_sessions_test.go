package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/schematest"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// TestHistorySessionsExportRecipe runs the export recipe docs/automation.md
// gives for a listed session: consume --source history --time-field
// received over the session's window returns as many messages as the
// session's message_count for each channel.
func TestHistorySessionsExportRecipe(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "private", "history.db")
	seedSessions(t, path)
	r := newTestRunner(t)
	run := runCLI(t, r, "history", "sessions", "--history", path)
	if run.code != 0 {
		t.Fatal(run.code, run.stderr)
	}
	schematest.AssertJSONL(t, []byte(run.stdout))
	var sessions int
	for line := range strings.Lines(run.stdout) {
		var s automation.HistorySession
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatal(err)
		}
		sessions++
		for _, channel := range s.Channels {
			export := runCLI(t, r, "consume", "--source", "history", "-t", channel.Channel, "--time-field", "received",
				"--since", s.Started.Format(time.RFC3339Nano), "--until", s.Ended.Format(time.RFC3339Nano), "--allow-partial", "--history", path)
			if export.code != 0 {
				t.Fatal(export.code, export.stderr)
			}
			if got := int64(strings.Count(export.stdout, "\n")); got != channel.MessageCount || got == 0 {
				t.Errorf("session %s #%s: message_count %d, the export recipe returns %d", s.Session, channel.Channel, channel.MessageCount, got)
			}
		}
	}
	if sessions != 2 {
		t.Fatalf("listed %d sessions, want 2:\n%s", sessions, run.stdout)
	}
}

// seedSessions writes two closed `twi record` sessions: alpha and beta from
// 0m to 10m, then alpha alone from 20m to 30m, with messages in each.
func seedSessions(t *testing.T, path string) {
	t.Helper()
	ctx := context.Background()
	s, err := sqlite.OpenWriterContext(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	record := func(channel string, n int, at time.Duration) automation.Record {
		received := base.Add(at)
		return automation.Record{SchemaVersion: 1, Type: "message", ID: fmt.Sprintf("%s-%d", channel, n), Channel: automation.Channel{ID: channel, Login: channel},
			Author: automation.Author{ID: "2", Login: "viewer"}, Text: "hello", EventAt: received, ReceivedAt: received, Transport: "irc"}
	}
	steps := []func() error{
		func() error { return s.BeginCapture(ctx, "alpha", "1", "irc", base) },
		func() error { return s.BeginCapture(ctx, "beta", "1", "irc", base) },
		func() error {
			_, err := s.AppendBatch(ctx, []automation.Record{record("alpha", 1, time.Minute), record("beta", 1, 2*time.Minute), record("alpha", 2, 3*time.Minute)})
			return err
		},
		func() error { return s.EndCapture(ctx, "1", base.Add(10*time.Minute), true) },
		func() error { return s.BeginCapture(ctx, "alpha", "2", "irc", base.Add(20*time.Minute)) },
		func() error {
			_, err := s.AppendBatch(ctx, []automation.Record{record("alpha", 3, 25*time.Minute)})
			return err
		},
		func() error { return s.EndCapture(ctx, "2", base.Add(30*time.Minute), true) },
		s.Close,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
}
