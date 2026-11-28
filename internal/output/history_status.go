package output

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// HistoryStatusV1 is the published history_status record
// (docs/schemas/history-status-v1.schema.json).
type HistoryStatusV1 struct {
	Type              string             `json:"type"`
	SchemaVersion     int                `json:"schema_version"`
	DatabaseSchema    int                `json:"database_schema"`
	Path              string             `json:"path"`
	PrivateFiles      bool               `json:"private_files"`
	Bytes             int64              `json:"bytes"`
	RetentionAge      string             `json:"retention_age"`
	MaxBytes          int64              `json:"max_bytes"`
	UUID              string             `json:"store_uuid"`
	HighWater         int64              `json:"high_water"`
	LowWater          int64              `json:"low_water"`
	CapturesTruncated bool               `json:"captures_truncated"`
	GapsTruncated     bool               `json:"gaps_truncated"`
	Captures          []HistoryCaptureV1 `json:"captures"`
	Gaps              []HistoryGapV1     `json:"gaps"`
}

// HistoryCaptureV1 has the fields of history.Capture in the same order, so
// a plain conversion maps one to the other.
type HistoryCaptureV1 struct {
	Channel   string     `json:"channel"`
	Session   string     `json:"session"`
	Transport string     `json:"transport"`
	Started   time.Time  `json:"started"`
	Ended     *time.Time `json:"ended"`
	Heartbeat time.Time  `json:"heartbeat"`
	Clean     bool       `json:"clean"`
	Healthy   bool       `json:"healthy"`
}

// HistoryGapV1 has the fields of history.Gap in the same order, so a plain
// conversion maps one to the other.
type HistoryGapV1 struct {
	Channel string    `json:"channel"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Cause   string    `json:"cause"`
	Lost    *int64    `json:"lost"`
}

// HistoryPruneV1 is the published history_prune record
// (docs/schemas/history-prune-v1.schema.json).
type HistoryPruneV1 struct {
	SchemaVersion int    `json:"schema_version"`
	Type          string `json:"type"`
	Records       int64  `json:"records"`
	Through       int64  `json:"through"`
	Bytes         int64  `json:"bytes"`
	DryRun        bool   `json:"dry_run"`
}

// WriteHistoryStatus writes s as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryStatus(w io.Writer, s HistoryStatusV1, format string) error {
	if format == "jsonl" {
		return json.NewEncoder(checkedWriter{w}).Encode(s)
	}
	_, err := fmt.Fprintf(w, "store %s sequence %d retained after %d captures %d gaps %d\n", s.UUID, s.HighWater, s.LowWater, len(s.Captures), len(s.Gaps))
	return err
}

// WriteHistoryPrune writes p as one JSON line for "jsonl", else as one
// summary text line.
func WriteHistoryPrune(w io.Writer, p HistoryPruneV1, format string) error {
	if format == "jsonl" {
		return json.NewEncoder(checkedWriter{w}).Encode(p)
	}
	_, err := fmt.Fprintf(w, "records %d through %d bytes %d dry-run %t\n", p.Records, p.Through, p.Bytes, p.DryRun)
	return err
}
