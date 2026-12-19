package historycmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history/sqlite"
)

func TestHistorySearchBoundedAndModerated(t *testing.T) {
	t.Parallel()
	path, s, _ := historyFixture(t, 3)
	ctx := context.Background()
	var out, diagnostics bytes.Buffer
	if code := sqliteHistory.runHistorySearch(ctx, []string{"--history", path, "--query", "hello", "--limit", "2", "--channel", "alpha", "-J"}, &out, &diagnostics); code != 0 {
		t.Fatal(code, diagnostics.String())
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte{'\n'})
	if len(lines) != 2 {
		t.Fatal("search limit ignored", out.String())
	}
	var r automation.Record
	if err := json.Unmarshal(lines[0], &r); err != nil || r.ID != "2" || r.Source != "history" {
		t.Fatal(r, err)
	}
	if _, _, err := s.Append(ctx, automation.Record{Type: "chat_cleared", Channel: automation.Channel{Login: "alpha"}, ReceivedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	diagnostics.Reset()
	if code := sqliteHistory.runHistorySearch(ctx, []string{"--history", path, "--query", "hello"}, &out, &diagnostics); code != 0 || out.Len() != 0 {
		t.Fatal(code, out.String(), diagnostics.String())
	}
}

func searchOutputIDs(t *testing.T, out []byte) []string {
	t.Helper()
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		return nil
	}
	lines := bytes.Split(trimmed, []byte{'\n'})
	ids := make([]string, len(lines))
	for i, line := range lines {
		var r automation.Record
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("line %d: %v (%q)", i, err, line)
		}
		ids[i] = r.ID
	}
	return ids
}

func richSearchFixture(t *testing.T) (string, time.Time) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "history.db")
	s, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	records := []automation.Record{
		{Type: "message", ID: "1", Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "u1", Login: "alice"}, Text: "speedrun one in a long filler sentence with extra words", EventAt: base.Add(-time.Hour), ReceivedAt: base},
		{Type: "message", ID: "2", Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "u2", Login: "bob"}, Text: "speedrunner two", EventAt: base.Add(-time.Hour), ReceivedAt: base.Add(10 * time.Second)},
		{Type: "message", ID: "3", Channel: automation.Channel{ID: "2", Login: "beta"}, Author: automation.Author{ID: "u1", Login: "alice"}, Text: "speedrunning three", EventAt: base.Add(-time.Hour), ReceivedAt: base.Add(20 * time.Second)},
		{Type: "message", ID: "4", Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "u1", Login: "alice"}, Text: "speedrun speedrun speedrun", EventAt: base.Add(-time.Hour), ReceivedAt: base.Add(30 * time.Second)},
		{Type: "message", ID: "5", Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "u1", Login: "alice"}, Text: "speedrun five", EventAt: base.Add(-time.Hour), ReceivedAt: base.Add(40 * time.Second)},
		{Type: "message", ID: "6", Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "u1", Login: "alice"}, Text: "hello world", EventAt: base.Add(-time.Hour), ReceivedAt: base.Add(50 * time.Second)},
	}
	if _, err := s.AppendBatch(context.Background(), records); err != nil {
		t.Fatal(err)
	}
	return path, base
}

func searchFlagCases(base time.Time) []struct {
	name string
	args []string
	want []string
} {
	t10 := base.Add(10 * time.Second).Format(time.RFC3339)
	t20 := base.Add(20 * time.Second).Format(time.RFC3339)
	t40 := base.Add(40 * time.Second).Format(time.RFC3339)
	t45 := base.Add(45 * time.Second).Format(time.RFC3339)
	return []struct {
		name string
		args []string
		want []string
	}{
		{"exact omits prefix extensions", []string{"--query", "speedrun"}, []string{"5", "4", "1"}},
		{"prefix includes extensions newest first", []string{"--query", "speedrun", "--prefix"}, []string{"5", "4", "3", "2", "1"}},
		{"author strips @ and folds case", []string{"--query", "speedrun", "--prefix", "--author", "@Bob"}, []string{"2"}},
		{"since and until half-open received window", []string{"--query", "speedrun", "--prefix", "--since", t10, "--until", t40}, []string{"4", "3", "2"}},
		{"until without since", []string{"--query", "speedrun", "--prefix", "--until", t20}, []string{"2", "1"}},
		{"order relevance ranks denser matches first", []string{"--query", "speedrun", "--order", "relevance"}, []string{"4", "5", "1"}},
		{"all flags combined", []string{"--query", "speed", "--prefix", "-t", "#Alpha", "--author", "@Alice", "--since", base.Format(time.RFC3339), "--until", t45, "--order", "relevance", "--limit", "2"}, []string{"4", "5"}},
		{"FTS5 operator syntax stays literal", []string{"--query", `" OR *`, "--prefix"}, nil},
		{"star in query without --prefix is literal", []string{"--query", "speed*"}, nil},
	}
}

func TestHistorySearchFlagsAndCombinations(t *testing.T) {
	t.Parallel()
	path, base := richSearchFixture(t)
	ctx := context.Background()
	for _, tc := range searchFlagCases(base) {
		t.Run(tc.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			args := append([]string{"--history", path}, tc.args...)
			if code := sqliteHistory.runHistorySearch(ctx, args, &out, &diagnostics); code != exitOK {
				t.Fatalf("code=%d stderr=%q", code, diagnostics.String())
			}
			if got := searchOutputIDs(t, out.Bytes()); !slices.Equal(got, tc.want) {
				t.Fatalf("got IDs %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHistorySearchRejectsBeforeOpeningStore(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing", "chat.db")
	cases := [][]string{
		{"--history", path, "--query", "hello", "--limit", "1001"},
		{"--history", path, "--query", "hello", "--limit", "0"},
		{"--history", path},
		{"--history", path, "--query", "   "},
		{"--history", path, "--query", "hello\x00world"},
		{"--history", path, "--query", "hello", "extra"},
		{"--history", path, "--query", "hello", "--order", "oldest"},
		{"--history", path, "--query", "hello", "--author", "#alpha"},
		{"--history", path, "--query", "hello", "--author", "@ bad"},
		{"--history", path, "--query", "hello", "--since", "not-a-time"},
		{"--history", path, "--query", "hello", "--until", "not-a-time"},
		{"--history", path, "--query", "hello", "--since", "2026-12-19T12:00:00Z", "--until", "2026-12-19T11:00:00Z"},
		{"--history", path, "--query", "hello", "--format", "text", "-J"},
		// Removed unused flags must fail with exit 2 (unknown flag).
		{"--history", path, "--query", "hello", "--account", "bot"},
		{"--history", path, "--query", "hello", "--config", "/tmp/twi.toml"},
		{"--history", path, "--query", "hello", "--connect-timeout", "5s"},
		{"--history", path, "--query", "hello", "--quiet"},
		{"--history", path, "--query", "hello", "-q"},
	}
	for _, args := range cases {
		var out, diagnostics bytes.Buffer
		if code := sqliteHistory.runHistorySearch(context.Background(), args, &out, &diagnostics); code != exitUsage || out.Len() != 0 {
			t.Fatalf("args %v: code=%d out=%q stderr=%q, want exit 2 and empty stdout", args, code, out.String(), diagnostics.String())
		}
	}
}

type searchErrorSink struct{ err error }

func (s searchErrorSink) Write([]byte) (int, error) { return 0, s.err }

func TestHistorySearchOutputExitContract(t *testing.T) {
	t.Parallel()
	path, _, _ := historyFixture(t, 1)
	for _, test := range []struct {
		err  error
		code exitCode
	}{{syscall.EPIPE, 0}, {io.ErrShortWrite, 7}} {
		var diagnostics bytes.Buffer
		code := sqliteHistory.runHistorySearch(context.Background(), []string{"--history", path, "--query", "hello"}, searchErrorSink{test.err}, &diagnostics)
		if code != test.code {
			t.Fatal(code, test.code, diagnostics.String())
		}
	}
}

func TestHistorySearchMissingDBAndCancellation(t *testing.T) {
	t.Parallel()
	var out, diagnostics bytes.Buffer
	code := sqliteHistory.runHistorySearch(context.Background(), []string{"--history", missingHistory(t), "--query", "hello"}, &out, &diagnostics)
	if code != parse.Coverage || !strings.Contains(diagnostics.String(), "history_unavailable") {
		t.Fatalf("missing DB: code=%d stderr=%q, want %d and history_unavailable", code, diagnostics.String(), parse.Coverage)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out.Reset()
	diagnostics.Reset()
	path, _, _ := historyFixture(t, 1)
	if code := sqliteHistory.runHistorySearch(ctx, []string{"--history", path, "--query", "hello"}, &out, &diagnostics); code != exitOK || diagnostics.Len() != 0 {
		t.Fatalf("canceled search: code=%d stderr=%q, want 0 and no diagnostics", code, diagnostics.String())
	}
}
