package output

import (
	"encoding/json"
	"fmt"
	"io"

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
