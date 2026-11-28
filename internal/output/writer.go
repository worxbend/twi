package output

import "io"

// CheckedWriter reports io.ErrShortWrite when the wrapped writer accepts
// fewer bytes than it was given without an error. fmt and encoding/json
// ignore a short count, so every output path wraps its sink in one.
type CheckedWriter struct{ io.Writer }

func (w CheckedWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}
