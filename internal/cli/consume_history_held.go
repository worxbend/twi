package cli

import (
	"bytes"
	"io"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/output"
)

// heldOutput is the output of the records a --cursor-file replay delivered
// since its last checkpoint. The checkpoint writes it out in one write, then
// replaces the cursor file, so a page or follow poll costs one write and one
// cursor file instead of one of each per record.
type heldOutput struct {
	buf bytes.Buffer
	// ends holds, in delivery order, the sequence of each held record and
	// the length buf had once it was added.
	ends []heldEnd
}

type heldEnd struct {
	seq int64
	end int
}

// add encodes r's output after the held output.
func (h *heldOutput) add(r history.StoredRecord, format string, textOnly bool) error {
	if err := output.Write(&h.buf, r.Record, format, textOnly); err != nil {
		return err
	}
	h.ends = append(h.ends, heldEnd{seq: r.Seq, end: h.buf.Len()})
	return nil
}

// writeTo writes the held output to w, then flushes w if it has a Flush
// method, as output.Write does, and empties it. When that fails, written is
// the sequence of the last record w took in full, 0 when there is none,
// and the output stays held.
func (h *heldOutput) writeTo(w io.Writer) (written int64, err error) {
	if h.buf.Len() == 0 {
		return 0, nil
	}
	n, err := output.CheckedWriter{Writer: w}.Write(h.buf.Bytes())
	if f, ok := w.(interface{ Flush() error }); ok && err == nil {
		// A failed flush leaves unknown which bytes went out.
		if err = f.Flush(); err != nil {
			n = 0
		}
	}
	if err != nil {
		for _, e := range h.ends {
			if e.end > n {
				break
			}
			written = e.seq
		}
		return written, err
	}
	h.buf.Reset()
	h.ends = h.ends[:0]
	return 0, nil
}
