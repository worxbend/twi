package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// WriteHistoryStatus writes s as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryStatus(w io.Writer, s automation.HistoryStatus, format string) error {
	if format == "jsonl" {
		return json.NewEncoder(CheckedWriter{w}).Encode(s)
	}
	_, err := fmt.Fprintf(w, "store %s sequence %d retained after %d captures %d gaps %d\n", s.UUID, s.HighWater, s.LowWater, len(s.Captures), len(s.Gaps))
	return err
}

// WriteHistoryPrune writes p as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryPrune(w io.Writer, p automation.HistoryPrune, format string) error {
	if format == "jsonl" {
		return json.NewEncoder(CheckedWriter{w}).Encode(p)
	}
	_, err := fmt.Fprintf(w, "records %d through %d bytes %d dry-run %t\n", p.Records, p.Through, p.Bytes, p.DryRun)
	return err
}

// WriteHistorySession writes s as one JSON line for "jsonl", else as one
// summary text line: the session, its origin and transport, start and end
// ("open" while capturing), clean and healthy, its channels and their
// message total.
func WriteHistorySession(w io.Writer, s automation.HistorySession, format string) error {
	w = CheckedWriter{w}
	if format == "jsonl" {
		return json.NewEncoder(w).Encode(s)
	}
	ended := "open"
	if s.Ended != nil {
		ended = s.Ended.Format(time.RFC3339Nano)
	}
	channels := make([]string, 0, len(s.Channels))
	var messages int64
	for _, c := range s.Channels {
		channels = append(channels, c.Channel)
		messages += c.MessageCount
	}
	_, err := fmt.Fprintf(w, "session %s %s %s started %s ended %s clean %t healthy %t channels %s messages %d\n",
		SafeText(s.Session), s.Origin, SafeText(s.Transport), s.Started.Format(time.RFC3339Nano), ended,
		s.Clean, s.Healthy, SafeText(strings.Join(channels, ",")), messages)
	return err
}

// WriteHistoryBackup writes b as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryBackup(w io.Writer, b automation.HistoryBackup, format string) error {
	w = CheckedWriter{w}
	if format == "jsonl" {
		return json.NewEncoder(w).Encode(b)
	}
	_, err := fmt.Fprintf(w, "backup %s bytes %d store %s schema %d sequence %d\n", SafeText(b.Path), b.Bytes, SafeText(b.UUID), b.DatabaseSchema, b.HighWater)
	return err
}
