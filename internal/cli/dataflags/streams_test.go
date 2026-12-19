package dataflags

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"testing/synctest"
)

type blockedWriter struct{ started, release chan struct{} }

func (w blockedWriter) Write(p []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(p), nil
}
func TestCancellationReleasesBlockedOutput(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		sink := blockedWriter{make(chan struct{}), make(chan struct{})}
		// The sink write outlives the canceled Write; release it so the
		// bubble ends with no goroutine left.
		defer close(sink.release)
		done := make(chan error, 1)
		go func() { _, err := (ContextWriter{ctx, sink}).Write([]byte("record")); done <- err }()
		<-sink.started
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		default:
			t.Fatal("blocked output ignored cancellation")
		}
	})
}

// halfWriter accepts half of every write and reports no error, which the
// io.Writer contract forbids.
type halfWriter struct{}

func (halfWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestContextWriterReportsShortWrite(t *testing.T) {
	t.Parallel()
	n, err := (ContextWriter{context.Background(), halfWriter{}}).Write([]byte("record"))
	if n != 3 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(n, err)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestContextWriterZeroesCountOnFlushError(t *testing.T) {
	t.Parallel()
	want := errors.New("flush failed")
	bw := bufio.NewWriter(failingWriter{err: want})
	n, err := (ContextWriter{context.Background(), bw}).Write([]byte("record"))
	if n != 0 || !errors.Is(err, want) {
		t.Fatalf("Write = (%d, %v), want (0, %v)", n, err, want)
	}
}

// BenchmarkContextWriter measures the per-write goroutine and copy that
// ContextWriter adds on the consume path: 10k JSONL records per iteration,
// written directly and through ContextWriter, to io.Discard and to a pipe.
func BenchmarkContextWriter(b *testing.B) {
	record := []byte(`{"schema_version":1,"type":"message","id":"8b2f0c1e-1d4b-4c55-9d1e-6a0f6c1f2a10","channel":{"id":"12345","login":"alpha"},"author":{"id":"67890","login":"viewer","display_name":"Viewer"},"text":"hello from the benchmark","event_at":"2026-11-29T12:00:00.123Z","received_at":"2026-11-29T12:00:00.125Z","time_source":"irc_server","transport":"irc","source":"live"}` + "\n")
	run := func(b *testing.B, sink io.Writer) {
		b.SetBytes(int64(len(record)) * 10000)
		b.ReportAllocs()
		for b.Loop() {
			for range 10000 {
				if _, err := sink.Write(record); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	b.Run("discard/direct", func(b *testing.B) { run(b, io.Discard) })
	b.Run("discard/context", func(b *testing.B) { run(b, ContextWriter{context.Background(), io.Discard}) })
	b.Run("pipe/direct", func(b *testing.B) { run(b, benchmarkPipe(b)) })
	b.Run("pipe/context", func(b *testing.B) { run(b, ContextWriter{context.Background(), benchmarkPipe(b)}) })
}

// benchmarkPipe returns the write end of an os.Pipe whose read end is drained
// until the benchmark ends.
func benchmarkPipe(b *testing.B) io.Writer {
	b.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		b.Fatal(err)
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, reader)
	}()
	b.Cleanup(func() {
		_ = writer.Close()
		<-drained
		_ = reader.Close()
	})
	return writer
}
