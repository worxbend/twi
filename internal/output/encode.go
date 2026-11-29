// Package output encodes stable automation records without lifecycle chatter.
package output

import (
	"encoding/json"
	"fmt"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
	"io"
	"strings"
	"time"
)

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
func SafeText(s string) string {
	s = strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
	return textsafe.Display(s)
}

// FromEvent forwards to fromtwitch.Record while callers migrate (T-099).
func FromEvent(e twitch.Event, received time.Time, transport automation.Transport) (automation.Record, bool) {
	return fromtwitch.Record(e, received, transport)
}
