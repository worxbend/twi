package automation

import "time"

// History record discriminators. They are wire strings, so they never change.
const (
	// RecordTypeHistoryStatus is the type of a `twi history status` record.
	RecordTypeHistoryStatus = "history_status"
	// RecordTypeHistoryPrune is the type of a `twi history prune` record.
	RecordTypeHistoryPrune = "history_prune"
	// RecordTypeHistorySession is the type of a `twi history sessions` record.
	RecordTypeHistorySession = "history_session"
	// RecordTypeHistoryBackup is the type of a `twi history backup` record.
	RecordTypeHistoryBackup = "history_backup"
)

// HistoryStatus is the published history_status record
// (docs/schemas/history-status-v1.schema.json).
type HistoryStatus struct {
	Type              string           `json:"type"`
	SchemaVersion     int              `json:"schema_version"`
	DatabaseSchema    int              `json:"database_schema"`
	Path              string           `json:"path"`
	PrivateFiles      bool             `json:"private_files"`
	Bytes             int64            `json:"bytes"`
	RetentionAge      string           `json:"retention_age"`
	MaxBytes          int64            `json:"max_bytes"`
	UUID              string           `json:"store_uuid"`
	HighWater         int64            `json:"high_water"`
	LowWater          int64            `json:"low_water"`
	CapturesTruncated bool             `json:"captures_truncated"`
	GapsTruncated     bool             `json:"gaps_truncated"`
	Captures          []HistoryCapture `json:"captures"`
	Gaps              []HistoryGap     `json:"gaps"`
}

// HistoryCapture has the fields of history.Capture in the same order, so a
// plain conversion maps one to the other.
type HistoryCapture struct {
	Channel   string     `json:"channel"`
	Session   string     `json:"session"`
	Transport string     `json:"transport"`
	Started   time.Time  `json:"started"`
	Ended     *time.Time `json:"ended"`
	Heartbeat time.Time  `json:"heartbeat"`
	Clean     bool       `json:"clean"`
	Healthy   bool       `json:"healthy"`
}

// HistoryGap has the fields of history.Gap in the same order, so a plain
// conversion maps one to the other.
type HistoryGap struct {
	Channel string    `json:"channel"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Cause   string    `json:"cause"`
	Lost    *int64    `json:"lost"`
}

// HistoryPrune is the published history_prune record
// (docs/schemas/history-prune-v1.schema.json).
type HistoryPrune struct {
	SchemaVersion int    `json:"schema_version"`
	Type          string `json:"type"`
	Records       int64  `json:"records"`
	Through       int64  `json:"through"`
	Bytes         int64  `json:"bytes"`
	DryRun        bool   `json:"dry_run"`
}

// HistorySession is the published history_session record
// (docs/schemas/history-session-v1.schema.json): one recorder session,
// read from its capture intervals.
type HistorySession struct {
	Type          string                  `json:"type"`
	SchemaVersion int                     `json:"schema_version"`
	Session       string                  `json:"session"`
	Origin        string                  `json:"origin"`
	Transport     string                  `json:"transport"`
	Started       time.Time               `json:"started"`
	Ended         *time.Time              `json:"ended"`
	Clean         bool                    `json:"clean"`
	Healthy       bool                    `json:"healthy"`
	Channels      []HistorySessionChannel `json:"channels"`
}

// HistorySessionChannel is one channel of a history_session record.
type HistorySessionChannel struct {
	Channel      string            `json:"channel"`
	Intervals    []HistoryInterval `json:"intervals"`
	MessageCount int64             `json:"message_count"`
	Partial      bool              `json:"partial"`
}

// HistoryInterval has the fields of history.SessionInterval in the same
// order, so a plain conversion maps one to the other.
type HistoryInterval struct {
	Started time.Time  `json:"started"`
	Ended   *time.Time `json:"ended"`
	Clean   bool       `json:"clean"`
}

// HistoryBackup is the published history_backup record
// (docs/schemas/history-backup-v1.schema.json).
type HistoryBackup struct {
	Type           string `json:"type"`
	SchemaVersion  int    `json:"schema_version"`
	Path           string `json:"path"`
	Bytes          int64  `json:"bytes"`
	UUID           string `json:"store_uuid"`
	DatabaseSchema int    `json:"database_schema"`
	HighWater      int64  `json:"high_water"`
}
