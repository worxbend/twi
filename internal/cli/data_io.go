package cli

import (
	"context"
	"io"

	"github.com/worxbend/twi/internal/output"
)

// contextWriter allows command cancellation to end a blocked pipe write.
// Writes remain serial: one request is outstanding at most. A writer that ignores
// cancellation may keep that one goroutine until its owner closes the sink.
type contextWriter struct {
	ctx    context.Context
	writer io.Writer
}
type writeResult struct {
	n   int
	err error
}

func (w contextWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	result := make(chan writeResult, 1)
	// The caller may reuse its buffer after cancellation; retain owned bytes.
	owned := append([]byte(nil), p...)
	go func() {
		n, err := output.CheckedWriter{Writer: w.writer}.Write(owned)
		if err == nil {
			if flush, ok := w.writer.(interface{ Flush() error }); ok {
				err = flush.Flush()
			}
		}
		result <- writeResult{n, err}
	}()
	select {
	case r := <-result:
		return r.n, r.err
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}
func dataStreams(ctx context.Context, stdout, stderr io.Writer) (io.Writer, io.Writer) {
	return contextWriter{ctx, stdout}, contextWriter{ctx, stderr}
}

// trackedWriter remembers its first write error. runTracked uses it to make a
// trackedStreams command exit exitLocalIO (7) when a stdout or stderr write
// fails.
type trackedWriter struct {
	writer io.Writer
	err    error
}

func (w *trackedWriter) Write(p []byte) (int, error) {
	n, err := output.CheckedWriter{Writer: w.writer}.Write(p)
	if err != nil && w.err == nil {
		w.err = err
	}
	return n, err
}
