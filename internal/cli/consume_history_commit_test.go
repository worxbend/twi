package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// historyPageSize is the record count of a replay page, which a
// --cursor-file run writes out before each checkpoint.
const historyPageSize = 256

// cursorPosition is the position in the cursor file at path, 0 before the
// file exists.
func cursorPosition(t *testing.T, path string) int64 {
	t.Helper()
	cp, err := history.ReadCheckpoint(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return cp.Position
}

// lineCount is the number of whole lines in b.
func lineCount(b []byte) int64 { return int64(bytes.Count(b, []byte("\n"))) }

// cursorWatch is stdout that notes, before each write, the cursor file's
// position and the lines written so far. In historyFixture every record is
// visible and the n-th has sequence n, so the two match while the cursor
// names exactly the output written.
type cursorWatch struct {
	bytes.Buffer
	t                *testing.T
	cursor           string
	positions, lines []int64
}

func (w *cursorWatch) Write(p []byte) (int, error) {
	w.positions = append(w.positions, cursorPosition(w.t, w.cursor))
	w.lines = append(w.lines, lineCount(w.Bytes()))
	return w.Buffer.Write(p)
}

func TestHistoryCursorFileNeverPassesWrittenOutput(t *testing.T) {
	t.Parallel()
	path, _, at := historyFixture(t, 700)
	o := historyOptions(path)
	o.cursorFile = filepath.Join(t.TempDir(), "cursor")
	out := &cursorWatch{t: t, cursor: o.cursorFile}
	var diagnostics bytes.Buffer
	if code := sqliteHistory.consumeHistory(context.Background(), o, at, out, &diagnostics); code != exitOK {
		t.Fatal(code, diagnostics.String())
	}
	want := []int64{0, historyPageSize, 2 * historyPageSize}
	if !slices.Equal(out.positions, want) || !slices.Equal(out.lines, want) {
		t.Fatalf("before each write the cursor was at %v with %v lines written, want both %v: one write per page", out.positions, out.lines, want)
	}
	if got := cursorPosition(t, o.cursorFile); got != 700 || lineCount(out.Bytes()) != 700 {
		t.Fatalf("cursor %d after %d lines, want 700 after 700", got, lineCount(out.Bytes()))
	}
}

// closingPipe is stdout that fails during its second write: it takes keep
// bytes of that write, runs onFail when set, then fails with err, or as a
// closed pipe does when err is nil.
type closingPipe struct {
	out    *bytes.Buffer
	keep   func(p []byte) int
	err    syscall.Errno
	onFail func()
	writes int
}

func (w *closingPipe) Write(p []byte) (int, error) {
	if w.writes++; w.writes == 1 {
		return w.out.Write(p)
	}
	n, _ := w.out.Write(p[:w.keep(p)])
	if w.onFail != nil {
		w.onFail()
	}
	err := w.err
	if err == 0 {
		err = syscall.EPIPE
	}
	return n, &os.PathError{Op: "write", Path: "/dev/stdout", Err: err}
}

// throughLine keeps the first n lines of a write and half of the next.
func throughLine(n int) func([]byte) int {
	return func(p []byte) int {
		end := 0
		for range n {
			end += bytes.IndexByte(p[end:], '\n') + 1
		}
		next := bytes.IndexByte(p[end:], '\n') + 1
		return end + next/2
	}
}

// cancelAtRefresh cancels the run once the replay refreshed record seq,
// before it delivers it.
type cancelAtRefresh struct {
	HistoryReadStore
	seq    int64
	cancel context.CancelFunc
}

func (r cancelAtRefresh) Refresh(ctx context.Context, rec history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	current, visible, err := r.HistoryReadStore.Refresh(ctx, rec, all)
	if rec.Seq == r.seq {
		r.cancel()
	}
	return current, visible, err
}

// TestHistoryCursorFileGracefulStopsLeaveExactCursor: --count, a closed
// pipe and cancellation each end a --cursor-file run inside its second page
// with the cursor at the last record written in full, so the next run
// neither repeats nor skips a record.
func TestHistoryCursorFileGracefulStopsLeaveExactCursor(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		count     int
		cancelAt  int64
		stdout    func(ctx context.Context, out *bytes.Buffer) io.Writer
		wantLines int64
	}{
		{name: "count", count: 300, wantLines: 300},
		{name: "closed pipe inside a record", stdout: func(_ context.Context, out *bytes.Buffer) io.Writer {
			return &closingPipe{out: out, keep: throughLine(44)}
		}, wantLines: 300},
		{name: "closed pipe before the page", stdout: func(_ context.Context, out *bytes.Buffer) io.Writer {
			return &closingPipe{out: out, keep: func([]byte) int { return 0 }}
		}, wantLines: historyPageSize},
		// runConsume binds stdout to the run's context, which then takes no
		// more output: the records held since the first page are not written.
		{name: "cancellation", cancelAt: 300, stdout: func(ctx context.Context, out *bytes.Buffer) io.Writer {
			stdout, _ := dataflags.Streams(ctx, out, io.Discard)
			return stdout
		}, wantLines: historyPageSize},
		{name: "cancellation with stdout that ignores it", cancelAt: 300, wantLines: 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path, _, at := historyFixture(t, 700)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			deps := sqliteHistory
			deps.openHistoryReader = func(ctx context.Context, path string) (HistoryReadStore, error) {
				store, err := sqliteHistory.openHistoryReader(ctx, path)
				if err != nil || tc.cancelAt == 0 {
					return store, err
				}
				return cancelAtRefresh{HistoryReadStore: store, seq: tc.cancelAt, cancel: cancel}, nil
			}
			o := historyOptions(path)
			o.cursorFile = filepath.Join(t.TempDir(), "cursor")
			o.count = tc.count
			var out bytes.Buffer
			var stdout io.Writer = &out
			if tc.stdout != nil {
				stdout = tc.stdout(ctx, &out)
			}
			var diagnostics bytes.Buffer
			if code := deps.consumeHistory(ctx, o, at, stdout, &diagnostics); code != exitOK || diagnostics.Len() != 0 {
				t.Fatal(code, diagnostics.String())
			}
			got, lines := cursorPosition(t, o.cursorFile), lineCount(out.Bytes())
			if got != tc.wantLines || lines != tc.wantLines {
				t.Fatalf("cursor %d after %d whole records, want %d after %d", got, lines, tc.wantLines, tc.wantLines)
			}
		})
	}
}

// TestHistoryCursorFileOutputFailure: an output failure inside a page is
// output_failed, exit 7, with the cursor at the last record written in
// full. A cursor file that cannot take that position is reported with it.
func TestHistoryCursorFileOutputFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		breakCursor bool
		want        string
	}{
		{name: "output", want: "output_failed: write /dev/stdout: input/output error\n"},
		{name: "output and cursor file", breakCursor: true,
			want: "output_failed: write /dev/stdout: input/output error; cursor file: history path must be a regular file, not a symlink\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path, _, at := historyFixture(t, 700)
			o := historyOptions(path)
			o.cursorFile = filepath.Join(t.TempDir(), "cursor")
			var out, diagnostics bytes.Buffer
			pipe := &closingPipe{out: &out, keep: throughLine(44), err: syscall.EIO}
			if tc.breakCursor {
				pipe.onFail = func() {
					if err := os.Remove(o.cursorFile); err != nil {
						t.Error(err)
					}
					if err := os.Symlink(path, o.cursorFile); err != nil {
						t.Error(err)
					}
				}
			}
			if code := sqliteHistory.consumeHistory(context.Background(), o, at, pipe, &diagnostics); code != exitLocalIO || diagnostics.String() != tc.want {
				t.Fatalf("exit %d with %q, want %d with %q", code, diagnostics.String(), exitLocalIO, tc.want)
			}
			if !tc.breakCursor {
				if got := cursorPosition(t, o.cursorFile); got != 300 || lineCount(out.Bytes()) != 300 {
					t.Fatalf("cursor %d after %d whole records, want 300 after 300", got, lineCount(out.Bytes()))
				}
			}
		})
	}
}

type errSink struct {
	err error
}

func (s errSink) Write([]byte) (int, error) {
	return 0, s.err
}

// TestHistoryCursorFileFlushFailureThroughStreamsLeavesCursorUnadvanced: a
// buffered stdout implementing Flush() wrapped by dataflags.Streams must not
// advance the cursor file when Flush() fails after accepting 0 bytes.
func TestHistoryCursorFileFlushFailureThroughStreamsLeavesCursorUnadvanced(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		errno    syscall.Errno
		wantCode exitCode
	}{
		{name: "EPIPE", errno: syscall.EPIPE, wantCode: exitOK},
		{name: "EIO", errno: syscall.EIO, wantCode: exitLocalIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path, _, at := historyFixture(t, 10)
			o := historyOptions(path)
			o.cursorFile = filepath.Join(t.TempDir(), "cursor")
			sink := errSink{err: &os.PathError{Op: "write", Path: "/dev/stdout", Err: tc.errno}}
			// Use a buffer larger than the 10-record page so bufio.Writer.Write
			// accepts all bytes and the failure occurs in Flush().
			bw := bufio.NewWriterSize(sink, 64*1024)
			stdout, _ := dataflags.Streams(context.Background(), bw, io.Discard)
			var diagnostics bytes.Buffer
			if code := sqliteHistory.consumeHistory(context.Background(), o, at, stdout, &diagnostics); code != tc.wantCode {
				t.Fatalf("exit %d (%s), want %d", code, diagnostics.String(), tc.wantCode)
			}
			if got := cursorPosition(t, o.cursorFile); got != 0 {
				t.Fatalf("cursor advanced to %d after failed flush, want 0", got)
			}
		})
	}
}

// followWatch observes cursor and output before each write and appends one
// new record on each of the first appendLimit writes so multiple follow
// polls run and checkpoint via end-of-poll without terminating on --count.
type followWatch struct {
	cursorWatch
	store       *sqlite.Store
	appendLimit int
	appended    int
	err         error
}

func (w *followWatch) Write(p []byte) (int, error) {
	n, err := w.cursorWatch.Write(p)
	if w.appended < w.appendLimit && w.err == nil {
		w.appended++
		now := time.Now().UTC()
		_, _, w.err = w.store.Append(context.Background(), automation.Record{
			Type:       "message",
			ID:         fmt.Sprintf("follow-%d", w.appended),
			Channel:    automation.Channel{ID: "1", Login: "alpha"},
			Text:       "during follow",
			EventAt:    now,
			ReceivedAt: now,
		})
	}
	return n, err
}

// TestHistoryCursorFileFollowCheckpointsEachPoll: a follow writes out and
// checkpoints what each poll read at end-of-poll (without --count), advancing
// the cursor after each poll before the next poll writes.
func TestHistoryCursorFileFollowCheckpointsEachPoll(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		path, s, at := historyFixture(t, 2)
		o := historyOptions(path)
		o.follow = true
		o.idle = 300 * time.Millisecond
		o.cursorFile = filepath.Join(t.TempDir(), "cursor")
		out := &followWatch{
			t:           t,
			cursor:      o.cursorFile,
			store:       s,
			appendLimit: 2,
		}
		var diagnostics bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if code := sqliteHistory.consumeHistory(ctx, o, at, out, &diagnostics); code != exitOK || out.err != nil {
			t.Fatal(code, out.err, diagnostics.String())
		}
		// Write 1: snapshot (records 1-2), cursor 0 -> 2.
		// Write 2: poll 1 (record 3), cursor 2 -> 3 at end-of-poll.
		// Write 3: poll 2 (record 4), cursor 3 -> 4 at end-of-poll, then idle exit.
		want := []int64{0, 2, 3}
		if !slices.Equal(out.positions, want) || !slices.Equal(out.lines, want) {
			t.Fatalf("before each write cursor was %v with %v lines written, want both %v", out.positions, out.lines, want)
		}
		if got := cursorPosition(t, o.cursorFile); got != 4 || lineCount(out.Bytes()) != 4 {
			t.Fatalf("cursor %d after %d records, want 4 after 4", got, lineCount(out.Bytes()))
		}
	})
}
