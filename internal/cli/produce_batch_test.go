package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/producer"
)

// fakeProduceRunner is a runner with saved-looking credentials whose
// delivery sends every text except "drop", which Twitch rejects. A non-nil
// quota error fails every send permit; atSetup runs when the delivery is
// built.
func fakeProduceRunner(t *testing.T, quota error, atSetup func()) *runner {
	t.Helper()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=fake-client", "TWI_TWITCH_OAUTH_TOKEN=fake-token")
	r.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
		atSetup()
		return producer.New(producer.Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: transportAuth{},
			Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
			Quota:    permitFunc(func(context.Context, string, string, producer.Role) error { return quota }),
			Sender: sendFunc(func(_ context.Context, request producer.Request) (producer.Acknowledgement, error) {
				if request.Text == "drop" {
					return producer.Acknowledgement{DropReason: &automation.DropReason{Code: "msg_rejected", Message: "rejected"}}, nil
				}
				return producer.Acknowledgement{MessageID: "m1", Sent: true}, nil
			})})
	}
	return r
}

// failAfterWriter accepts its first ok writes, then fails every write.
type failAfterWriter struct{ ok int }

func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.ok == 0 {
		return 0, io.ErrClosedPipe
	}
	w.ok--
	return len(p), nil
}

// oversizedRecord is one line longer than the 64 KiB producer record limit
// and the scanner buffer, so the reader stops with bufio.ErrTooLong.
var oversizedRecord = strings.Repeat("x", maxProduceRecord+3)

// CLI-011 / PLAN §7: a batch exits 7 on a local output or storage failure,
// else 8 when a success and a failure mix, else with its first failure.
func TestProduceExitPrecedence(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		args     []string
		stdin    string
		quota    error
		cancel   bool
		stdout   io.Writer
		wantCode exitCode
	}{
		{name: "all sent", args: []string{"-m", "ok", "-m", "ok"}, wantCode: exitOK},
		{name: "rejected only", args: []string{"-m", "drop"}, wantCode: exitRejected},
		{name: "sent then rejected stops mixed", args: []string{"-m", "ok", "-m", "drop", "-m", "ok"}, wantCode: exitPartialBatch},
		{name: "rejected then sent continues mixed", args: []string{"--on-error", "continue", "-m", "drop", "-m", "ok"}, wantCode: exitPartialBatch},
		{name: "local storage failure", args: []string{"-m", "ok"}, quota: errors.New("journal unreadable"), wantCode: exitLocalIO},
		{name: "output failure beats mixed", args: []string{"-m", "ok", "-m", "ok"}, stdout: &failAfterWriter{ok: 1}, wantCode: exitLocalIO},
		{name: "cancelled before the first send", args: []string{"-m", "ok"}, cancel: true, wantCode: exitUnavailable},
		{name: "cancelled file input", args: []string{"--file", "-"}, stdin: "ok\n", cancel: true, wantCode: exitUnavailable},
		{name: "file all sent", args: []string{"--file", "-"}, stdin: "ok\nok\n", wantCode: exitOK},
		{name: "oversized line first", args: []string{"--file", "-"}, stdin: oversizedRecord + "\n", wantCode: exitUsage},
		{name: "oversized line after a send", args: []string{"--file", "-"}, stdin: "ok\n" + oversizedRecord + "\n", wantCode: exitPartialBatch},
		{name: "rejected line then oversized", args: []string{"--on-error", "continue", "--file", "-"}, stdin: "drop\n" + oversizedRecord + "\n", wantCode: exitRejected},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			atSetup := func() {}
			if tt.cancel {
				atSetup = cancel
			}
			stdout := tt.stdout
			if stdout == nil {
				stdout = io.Discard
			}
			var stderr bytes.Buffer

			code := fakeProduceRunner(t, tt.quota, atSetup).runProduce(ctx, invocation{args: append([]string{"-t", "alpha"}, tt.args...), stdin: strings.NewReader(tt.stdin), stdout: stdout, stderr: &stderr})

			if code != tt.wantCode {
				t.Fatalf("code %d, want %d; stderr %s", code, tt.wantCode, stderr.String())
			}
		})
	}
}

// CLI-011: an input record over 64 KiB gets an invalid receipt at the next
// input index that names the limit, then a diagnostic on stderr.
func TestProduceOversizedRecordReceipt(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"lines", "jsonl"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			first := "ok"
			if format == "jsonl" {
				first = `{"text":"ok"}`
			}
			var stdout, stderr bytes.Buffer

			code := newTestRunner(t).runProduce(context.Background(), invocation{args: []string{"--dry-run", "-t", "alpha", "--input-format", format, "--file", "-"}, stdin: strings.NewReader(first + "\n" + oversizedRecord + "\n"), stdout: &stdout, stderr: &stderr})

			if code != exitPartialBatch {
				t.Fatalf("code %d, want %d; stderr %s", code, exitPartialBatch, stderr.String())
			}
			decoder := json.NewDecoder(&stdout)
			var validated, oversized automation.SendResult
			if err := errors.Join(decoder.Decode(&validated), decoder.Decode(&oversized)); err != nil {
				t.Fatalf("decode receipts: %v; stdout %s", err, stdout.String())
			}
			want := automation.DropReason{Code: "invalid_input", Message: "input record exceeds 64 KiB"}
			if oversized.InputIndex != 2 || oversized.Status != "invalid" || oversized.Channel.Login != "" || oversized.DropReason == nil || *oversized.DropReason != want {
				t.Fatalf("oversized receipt %+v", oversized)
			}
			if !strings.Contains(stderr.String(), "input record exceeds 64 KiB") {
				t.Fatalf("stderr %s", stderr.String())
			}
		})
	}
}

// TestForEachFileRecordEarlyStopExitsReaderGoroutine proves under synctest and
// -race that stopping early on a file or stdin cancels the per-file reader,
// closes the opened file, and leaves no reader goroutine behind.
func TestForEachFileRecordEarlyStopExitsReaderGoroutine(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("hello\n", 1000)
	path := filepath.Join(t.TempDir(), "records.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		path string
	}{
		{name: "file", path: path},
		{name: "stdin", path: "-"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				seen := 0
				err := batchRecordReader{stdin: strings.NewReader(content), delimiter: "newline"}.forEachFile(context.Background(), tt.path, func(context.Context, []byte) bool {
					seen++
					return false
				})
				if !errors.Is(err, errBatchStopped) || seen != 1 {
					t.Fatalf("forEachFile = %v (seen=%d), want errBatchStopped after 1 record", err, seen)
				}
			})
		})
	}
}

// failingReader fails every read with err.
type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// An input produce cannot read ends the batch with exit 7 and an input_error
// diagnostic that keeps the cause: the path and errno of a file that would
// not open, or the error of a failing stdin.
func TestProduceInputErrorDiagnosticKeepsTheCause(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "missing.txt")
	_, openErr := os.Open(missing)
	if !errors.Is(openErr, fs.ErrNotExist) {
		t.Fatalf("open missing input = %v, want fs.ErrNotExist", openErr)
	}
	for _, tt := range []struct {
		name  string
		file  string
		stdin io.Reader
		want  []string
	}{
		{name: "missing file", file: missing, stdin: strings.NewReader(""), want: []string{"cannot open producer input file: ", missing, openErr.Error()}},
		{name: "failing stdin", file: "-", stdin: failingReader{errors.New("stdin pipe reset by peer")}, want: []string{"producer input read failed: stdin pipe reset by peer"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer

			code := newTestRunner(t).runProduce(context.Background(), invocation{args: []string{"--dry-run", "-t", "alpha", "--diagnostic-format", "jsonl", "--file", tt.file}, stdin: tt.stdin, stdout: io.Discard, stderr: &stderr})

			var diagnostic automation.Diagnostic
			if err := json.Unmarshal(stderr.Bytes(), &diagnostic); err != nil {
				t.Fatalf("decode diagnostic: %v; stderr %s", err, stderr.String())
			}
			if code != exitLocalIO || diagnostic.Code != "input_error" {
				t.Fatalf("code %d, diagnostic %+v; want %d and input_error", code, diagnostic, exitLocalIO)
			}
			for _, want := range tt.want {
				if !strings.Contains(diagnostic.Message, want) {
					t.Errorf("diagnostic message %q does not contain %q", diagnostic.Message, want)
				}
			}
		})
	}
}
