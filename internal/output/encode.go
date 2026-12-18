// Package output encodes stable automation records without lifecycle chatter.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/textsafe"
)

// Write writes r to w as one JSON line when format is "jsonl", else as one
// text line (only the message text when textOnly is set), then flushes w if
// it has a Flush method.
func Write(w io.Writer, r automation.Record, format string, textOnly bool) (err error) {
	original := w
	defer func() {
		if err == nil {
			if f, ok := original.(interface{ Flush() error }); ok {
				err = f.Flush()
			}
		}
	}()
	w = CheckedWriter{w}
	if format == "jsonl" {
		return json.NewEncoder(w).Encode(r)
	}
	text := SafeText(r.Text)
	if textOnly {
		_, err = fmt.Fprintln(w, text)
		return err
	}
	_, err = fmt.Fprintf(w, "%s #%s %s: %s\n", r.EventAt.Format(time.RFC3339Nano), SafeText(r.Channel.Login), SafeText(r.Author.Login), text)
	return err
}

// SafeText escapes newlines, carriage returns and tabs and drops other
// terminal controls, so s prints on a single line.
func SafeText(s string) string {
	s = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
	return textsafe.Display(s)
}
