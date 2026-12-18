package cli

import (
	"io"

	"github.com/worxbend/twi/internal/output"
)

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
