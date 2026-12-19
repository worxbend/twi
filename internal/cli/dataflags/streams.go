package dataflags

import (
	"context"
	"io"

	"github.com/worxbend/twi/internal/output"
)

// ContextWriter allows command cancellation to end a blocked pipe write.
// Writes remain serial: one request is outstanding at most. A writer that ignores
// cancellation may keep that one goroutine until its owner closes the sink.
type ContextWriter struct {
	Ctx    context.Context
	Writer io.Writer
}
type writeResult struct {
	n   int
	err error
}

func (w ContextWriter) Write(p []byte) (int, error) {
	if err := w.Ctx.Err(); err != nil {
		return 0, err
	}
	result := make(chan writeResult, 1)
	// The caller may reuse its buffer after cancellation; retain owned bytes.
	owned := append([]byte(nil), p...)
	go func() {
		n, err := output.CheckedWriter{Writer: w.Writer}.Write(owned)
		if err == nil {
			if flush, ok := w.Writer.(interface{ Flush() error }); ok {
				if err = flush.Flush(); err != nil {
					n = 0
				}
			}
		}
		result <- writeResult{n, err}
	}()
	select {
	case r := <-result:
		return r.n, r.err
	case <-w.Ctx.Done():
		return 0, w.Ctx.Err()
	}
}

// Streams binds stdout and stderr to ctx, so cancellation ends a blocked write.
func Streams(ctx context.Context, stdout, stderr io.Writer) (io.Writer, io.Writer) {
	return ContextWriter{ctx, stdout}, ContextWriter{ctx, stderr}
}
