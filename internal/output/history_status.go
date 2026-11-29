package output

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/automation"
)

// Forwarders for the published history DTOs, now in automation (T-177).
type (
	HistoryStatusV1  = automation.HistoryStatus
	HistoryCaptureV1 = automation.HistoryCapture
	HistoryGapV1     = automation.HistoryGap
	HistoryPruneV1   = automation.HistoryPrune
)

// WriteHistoryStatus writes s as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryStatus(w io.Writer, s HistoryStatusV1, format string) error {
	if format == "jsonl" {
		return json.NewEncoder(CheckedWriter{w}).Encode(s)
	}
	_, err := fmt.Fprintf(w, "store %s sequence %d retained after %d captures %d gaps %d\n", s.UUID, s.HighWater, s.LowWater, len(s.Captures), len(s.Gaps))
	return err
}

// WriteHistoryPrune writes p as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryPrune(w io.Writer, p HistoryPruneV1, format string) error {
	if format == "jsonl" {
		return json.NewEncoder(CheckedWriter{w}).Encode(p)
	}
	_, err := fmt.Fprintf(w, "records %d through %d bytes %d dry-run %t\n", p.Records, p.Through, p.Bytes, p.DryRun)
	return err
}
