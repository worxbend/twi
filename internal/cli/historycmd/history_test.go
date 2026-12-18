package historycmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
)

func TestHistoryPruneDefaultsToSevenDayRetention(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	if code := sqliteHistory.Run(context.Background(), Invocation{Args: []string{"prune", "--help"}, Stdout: &stdout, Stderr: &stderr}); code != 0 {
		t.Fatal(code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "older than this age (default 168h0m0s)") {
		t.Fatalf("prune help lacks the 7-day retention default:\n%s", stdout.String())
	}
}

// TestHistoryOutputBytesArePinned pins the exact bytes of history status,
// prune and sessions in both formats (T-072, DATA-015), so moving the
// published history_status, history_prune and history_session DTOs cannot
// reorder or rename a field.
func TestHistoryOutputBytesArePinned(t *testing.T) {
	t.Parallel()
	path, uuid := pinnedHistoryStore(t)
	quotedPath, err := json.Marshal(path)
	if err != nil {
		t.Fatal(err)
	}
	volatile := strings.NewReplacer(string(quotedPath), `"<path>"`, uuid, "<uuid>")
	jsonBytes := regexp.MustCompile(`"bytes":[0-9]+`)
	textBytes := regexp.MustCompile(`bytes [0-9]+`)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"status jsonl", []string{"status"}, `{"type":"history_status","schema_version":1,"database_schema":8,"path":"<path>","private_files":true,"bytes":0,"retention_age":"168h0m0s","max_bytes":1073741824,"store_uuid":"<uuid>","high_water":2,"low_water":0,"captures_truncated":false,"gaps_truncated":false,"captures":[{"channel":"beta","session":"open","transport":"eventsub","started":"2020-01-02T04:00:00Z","ended":null,"heartbeat":"2020-01-02T04:00:30Z","clean":false,"healthy":false},{"channel":"alpha","session":"closed","transport":"irc","started":"2020-01-02T03:00:00Z","ended":"2020-01-02T03:30:00Z","heartbeat":"2020-01-02T03:30:00Z","clean":true,"healthy":false}],"gaps":[{"channel":"alpha","start":"2020-01-02T03:20:00Z","end":"2020-01-02T03:21:00Z","cause":"upstream_overflow","lost":3},{"channel":"alpha","start":"2020-01-02T03:10:00Z","end":"2020-01-02T03:11:00Z","cause":"network","lost":null}]}` + "\n"},
		{"status text", []string{"status", "--format", "text"}, "store <uuid> sequence 2 retained after 0 captures 2 gaps 2\n"},
		{"prune jsonl", []string{"prune", "--dry-run", "--retention", "1h"}, `{"schema_version":1,"type":"history_prune","records":2,"through":2,"bytes":0,"dry_run":true}` + "\n"},
		{"prune text", []string{"prune", "--dry-run", "--retention", "1h", "--format", "text"}, "records 2 through 2 bytes 0 dry-run true\n"},
		{"sessions jsonl", []string{"sessions"}, `{"type":"history_session","schema_version":1,"session":"open","origin":"record","transport":"eventsub","started":"2020-01-02T04:00:00Z","ended":null,"clean":false,"healthy":false,"channels":[{"channel":"beta","intervals":[{"started":"2020-01-02T04:00:00Z","ended":null,"clean":false}],"message_count":0,"partial":false}]}` + "\n" +
			`{"type":"history_session","schema_version":1,"session":"closed","origin":"record","transport":"irc","started":"2020-01-02T03:00:00Z","ended":"2020-01-02T03:30:00Z","clean":true,"healthy":false,"channels":[{"channel":"alpha","intervals":[{"started":"2020-01-02T03:00:00Z","ended":"2020-01-02T03:30:00Z","clean":true}],"message_count":2,"partial":false}]}` + "\n"},
		{"sessions text", []string{"sessions", "--format", "text", "-t", "alpha"}, "session closed record irc started 2020-01-02T03:00:00Z ended 2020-01-02T03:30:00Z clean true healthy false channels alpha messages 2\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := sqliteHistory.Run(context.Background(), Invocation{Args: append(tt.args, "--history", path), Stdout: &stdout, Stderr: &stderr}); code != 0 {
				t.Fatal(code, stderr.String())
			}
			got := volatile.Replace(stdout.String())
			got = jsonBytes.ReplaceAllString(got, `"bytes":0`)
			got = textBytes.ReplaceAllString(got, "bytes 0")
			if got != tt.want {
				t.Errorf("output changed\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}

// pinnedHistoryStore builds a closed store with fixed past timestamps and
// returns its path and UUID, the only values besides sizes that vary per run.
func pinnedHistoryStore(t *testing.T) (string, string) {
	t.Helper()
	ctx := context.Background()
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "history.sqlite3")
	store, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	at := time.Date(2020, 1, 2, 3, 0, 0, 0, time.UTC)
	lost := int64(3)
	steps := []error{
		store.BeginCapture(ctx, "alpha", "closed", "irc", at),
		store.EndCapture(ctx, "closed", at.Add(30*time.Minute), true),
		store.BeginCapture(ctx, "beta", "open", "eventsub", at.Add(time.Hour)),
		store.Heartbeat(ctx, "open", at.Add(time.Hour+30*time.Second)),
		store.AddGap(ctx, history.Gap{Channel: "alpha", Start: at.Add(10 * time.Minute), End: at.Add(11 * time.Minute), Cause: "network"}),
		store.AddGap(ctx, history.Gap{Channel: "alpha", Start: at.Add(20 * time.Minute), End: at.Add(21 * time.Minute), Cause: "upstream_overflow", Lost: &lost}),
	}
	for i, id := range []string{"first", "second"} {
		received := at.Add(time.Duration(i+1) * time.Minute)
		_, _, err := store.Append(ctx, automation.Record{SchemaVersion: 1, Type: "message", ID: id, Channel: automation.Channel{ID: "1", Login: "alpha"}, Author: automation.Author{ID: "2"}, Text: "body", EventAt: received, ReceivedAt: received, Transport: "irc"})
		steps = append(steps, err)
	}
	if err := errors.Join(steps...); err != nil {
		t.Fatal(err)
	}
	return path, store.UUID()
}

func TestHistoryRejectsPositionalArgsViaDiagnostic(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	code := sqliteHistory.Run(context.Background(), Invocation{
		Args:   []string{"status", "--diagnostic-format", "jsonl", "extra"},
		Stdout: &stdout,
		Stderr: &stderr,
	})
	if code != exitUsage {
		t.Fatalf("code = %d, want %d; stderr=%q", code, exitUsage, stderr.String())
	}
	var diag map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stderr.Bytes()), &diag); err != nil {
		t.Fatalf("stderr is not JSONL diagnostic: %v (%q)", err, stderr.String())
	}
	if diag["code"] != "invalid_arguments" || !strings.Contains(stderr.String(), "unexpected positional arguments") {
		t.Fatalf("diagnostic = %q, want invalid_arguments for unexpected positional arguments", stderr.String())
	}
}

func TestHistoryWriterCloseFailureReportsStorageFailed(t *testing.T) {
	t.Parallel()
	for _, subcmd := range []string{"upgrade", "prune"} {
		t.Run(subcmd, func(t *testing.T) {
			deps := Hooks{
				OpenExistingWriter: func(context.Context, string) (WriteStore, error) {
					return &noopHistoryWriteStore{closeErr: errors.New("lock release failed")}, nil
				},
			}
			var stdout, stderr bytes.Buffer
			code := deps.Run(context.Background(), Invocation{
				Args:   []string{subcmd, "--history", "/tmp/unused.db", "--diagnostic-format", "jsonl"},
				Stdout: &stdout,
				Stderr: &stderr,
			})
			if code != exitLocalIO {
				t.Fatalf("code = %d, want %d; stderr=%q", code, exitLocalIO, stderr.String())
			}
			var diag map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(stderr.Bytes()), &diag); err != nil {
				t.Fatalf("stderr is not JSONL diagnostic: %v (%q)", err, stderr.String())
			}
			if diag["code"] != "storage_failed" || !strings.Contains(stderr.String(), "lock release failed") {
				t.Fatalf("diagnostic = %q, want storage_failed with close error", stderr.String())
			}
		})
	}
}

// failingMaintenanceStore is a history writer whose Status and Prune fail
// with err, or succeed when err is nil.
type failingMaintenanceStore struct {
	noopHistoryWriteStore
	err error
}

func (s *failingMaintenanceStore) Status(context.Context) (history.StoreStatus, error) {
	return history.StoreStatus{}, s.err
}

func (s *failingMaintenanceStore) Prune(context.Context, history.Retention, bool) (history.PruneReport, error) {
	return history.PruneReport{}, s.err
}

// History maintenance tells a store failure from a failure to write its
// result: storage_failed and output_failed, both local failures (exit 7).
func TestHistoryMaintenanceSeparatesStoreAndOutputFailures(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		storeErr error
		stdout   io.Writer
		wantCode string
		wantText string
	}{
		{name: "store", storeErr: errors.New("database locked"), stdout: io.Discard, wantCode: "storage_failed", wantText: "database locked"},
		{name: "output", stdout: shortWriter{}, wantCode: "output_failed", wantText: "closed pipe"},
	} {
		for _, subcmd := range []string{"upgrade", "prune"} {
			t.Run(tt.name+" "+subcmd, func(t *testing.T) {
				t.Parallel()
				deps := Hooks{
					OpenExistingWriter: func(context.Context, string) (WriteStore, error) {
						return &failingMaintenanceStore{err: tt.storeErr}, nil
					},
				}
				var stderr bytes.Buffer

				code := deps.Run(context.Background(), Invocation{
					Args:   []string{subcmd, "--history", "/tmp/unused.db", "--diagnostic-format", "jsonl"},
					Stdout: tt.stdout,
					Stderr: &stderr,
				})

				if code != exitLocalIO {
					t.Fatalf("code = %d, want %d; stderr=%q", code, exitLocalIO, stderr.String())
				}
				var diag map[string]any
				if err := json.Unmarshal(bytes.TrimSpace(stderr.Bytes()), &diag); err != nil {
					t.Fatalf("stderr is not one JSONL diagnostic: %v (%q)", err, stderr.String())
				}
				if diag["code"] != tt.wantCode || !strings.Contains(stderr.String(), tt.wantText) {
					t.Fatalf("diagnostic = %q, want %s naming %q", stderr.String(), tt.wantCode, tt.wantText)
				}
			})
		}
	}
}
