package historycmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/schematest"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// runHistory runs `twi history args...` over the SQLite hooks.
func runHistory(t *testing.T, args ...string) (exitCode, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := sqliteHistory.Run(t.Context(), Invocation{Args: args, Stdout: &stdout, Stderr: &stderr})
	return code, stdout.String(), stderr.String()
}

// TestHistoryBackupWritesAStoreTheReadersOpen: the history_backup record
// matches its schema, and `history status` and `history sessions` read the
// copy as the store it came from.
func TestHistoryBackupWritesAStoreTheReadersOpen(t *testing.T) {
	t.Parallel()
	path, uuid := pinnedHistoryStore(t)
	to := filepath.Join(t.TempDir(), "backups", "history.sqlite3")
	code, stdout, stderr := runHistory(t, "backup", "--history", path, "--to", to)
	if code != exitOK {
		t.Fatal(code, stderr)
	}
	schematest.AssertJSONL(t, []byte(stdout))
	var record automation.HistoryBackup
	if err := json.Unmarshal([]byte(stdout), &record); err != nil {
		t.Fatal(err)
	}
	if record.Path != to || record.UUID != uuid || record.HighWater != 2 || record.Bytes <= 0 {
		t.Fatalf("backup record = %+v, want %s of store %s through 2", record, to, uuid)
	}
	for _, read := range [][]string{{"status"}, {"sessions"}} {
		code, fromStore, stderr := runHistory(t, append(read, "--history", path)...)
		if code != exitOK {
			t.Fatal(read, code, stderr)
		}
		code, fromCopy, stderr := runHistory(t, append(read, "--history", to)...)
		if code != exitOK {
			t.Fatal(read, code, stderr)
		}
		if read[0] == "status" {
			fromStore, fromCopy = statusIdentity(t, fromStore), statusIdentity(t, fromCopy)
		}
		if fromStore != fromCopy {
			t.Errorf("history %s of the copy differs:\nstore %s\ncopy  %s", read[0], fromStore, fromCopy)
		}
	}
	code, stdout, _ = runHistory(t, "backup", "--history", path, "--to", filepath.Join(t.TempDir(), "text", "history.sqlite3"), "--format", "text")
	if code != exitOK || !strings.HasPrefix(stdout, "backup ") || !strings.Contains(stdout, " store "+uuid+" schema 8 sequence 2\n") {
		t.Fatalf("text backup = %d %q", code, stdout)
	}
}

// statusIdentity is a history_status record without its path, size and
// file privacy, which differ between a store and its copy.
func statusIdentity(t *testing.T, line string) string {
	t.Helper()
	var status automation.HistoryStatus
	if err := json.Unmarshal([]byte(line), &status); err != nil {
		t.Fatal(err)
	}
	status.Path, status.Bytes = "", 0
	out, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestHistoryBackupExitCodes(t *testing.T) {
	t.Parallel()
	path, _ := pinnedHistoryStore(t)
	existing := filepath.Join(filepath.Dir(missingHistory(t)), "existing.sqlite3")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		code exitCode
		diag string
	}{
		{"--to is required", []string{"--history", path}, exitUsage, "invalid_arguments"},
		{"no positional arguments", []string{"--history", path, "--to", filepath.Join(t.TempDir(), "b.db"), "extra"}, exitUsage, "invalid_arguments"},
		{"a missing store", []string{"--history", missingHistory(t), "--to", filepath.Join(t.TempDir(), "b.db")}, 6, "history_unavailable"},
		{"an existing destination", []string{"--history", path, "--to", existing}, exitLocalIO, "storage_failed\",\"message\":\"open " + existing + ": file exists"},
		{"an unsafe directory", []string{"--history", path, "--to", filepath.Join(shared, "b.db")}, exitLocalIO, "storage_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runHistory(t, append([]string{"backup", "--diagnostic-format", "jsonl"}, tt.args...)...)
			if code != tt.code || stdout != "" || !strings.Contains(stderr, `"code":"`+tt.diag+`"`) {
				t.Fatalf("code %d stdout %q stderr %q; want %d and %s", code, stdout, stderr, tt.code, tt.diag)
			}
		})
	}
	if entries, err := os.ReadDir(shared); err != nil || len(entries) != 0 {
		t.Fatalf("the unsafe directory holds %d entries (%v)", len(entries), err)
	}
}

// TestHistoryBackupRefusesARunningRecorder: while a writer holds the store,
// a backup exits 7 without creating its destination.
func TestHistoryBackupRefusesARunningRecorder(t *testing.T) {
	t.Parallel()
	path, _ := pinnedHistoryStore(t)
	writer, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	to := filepath.Join(t.TempDir(), "backup.sqlite3")
	code, _, stderr := runHistory(t, "backup", "--history", path, "--to", to)
	if code != exitLocalIO || !strings.HasPrefix(stderr, "history_unavailable: history writer already active") {
		t.Fatalf("code %d stderr %q, want 7 and history_unavailable", code, stderr)
	}
	if _, err := os.Stat(to); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused backup created its destination: %v", err)
	}
}

func TestHistorySessionsArgumentsAndStore(t *testing.T) {
	t.Parallel()
	path, _ := pinnedHistoryStore(t)
	code, stdout, stderr := runHistory(t, "sessions", "--history", path, "--since", "2020-01-02T03:45:00Z", "--limit", "5")
	if code != exitOK || strings.Count(stdout, "\n") != 1 || !strings.Contains(stdout, `"session":"open"`) {
		t.Fatalf("sessions since 03:45 = %d %q %q, want only the open session", code, stdout, stderr)
	}
	schematest.AssertJSONL(t, []byte(stdout))
	for _, args := range [][]string{
		{"--limit", "0"}, {"--limit", "1001"}, {"--since", "yesterday"}, {"--channel", "not a login"}, {"extra"},
	} {
		code, stdout, stderr := runHistory(t, append([]string{"sessions", "--history", missingHistory(t)}, args...)...)
		if code != exitUsage || stdout != "" || !strings.HasPrefix(stderr, "invalid_arguments: ") {
			t.Errorf("sessions %v = %d %q %q, want 2 before opening the store", args, code, stdout, stderr)
		}
	}
	if code, _, stderr := runHistory(t, "sessions", "--history", missingHistory(t)); code != 6 || !strings.HasPrefix(stderr, "history_unavailable: ") {
		t.Fatalf("sessions of a missing store = %d %q, want 6", code, stderr)
	}
}

func TestHistorySessionsOutputFailure(t *testing.T) {
	t.Parallel()
	path, _ := pinnedHistoryStore(t)
	var stderr bytes.Buffer
	code := sqliteHistory.Run(context.Background(), Invocation{Args: []string{"sessions", "--history", path}, Stdout: shortWriter{}, Stderr: &stderr})
	if code != exitLocalIO || !strings.HasPrefix(stderr.String(), "output_failed: ") {
		t.Fatalf("code %d stderr %q, want 7 and output_failed", code, stderr.String())
	}
}
