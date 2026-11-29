package history

import "time"

// Capture and maintenance policy. The values are coupled: an open capture
// interval stays live across several missed heartbeats, and the WAL may
// grow to the maintenance reserve that writes keep free.
const (
	// HeartbeatInterval is how often a recorder marks its capture live.
	HeartbeatInterval = 2 * time.Second
	// HeartbeatFreshness is the oldest heartbeat that still counts an open
	// capture interval as live. It spans at least three heartbeats.
	HeartbeatFreshness = 15 * time.Second
	// MaintenanceReserveBytes is the free disk an append requires, the WAL
	// size limit, and the slack over the byte budget a prune accepts.
	MaintenanceReserveBytes = 4 << 20
	// ReclaimPassLimit bounds the checkpoint and vacuum passes of one prune.
	ReclaimPassLimit = 64
	// ReclaimPageRows is how many of the oldest events one reclaim pass deletes.
	ReclaimPageRows = 1024
	// MaxPageSize is the largest page ReadThrough returns.
	MaxPageSize = 1024
)

// MaxBatch is the most records one AppendBatch commits.
const MaxBatch = 100

type Retention struct {
	Age      time.Duration
	MaxBytes int64
	Now      time.Time
}

// PruneReport is what Prune removed, or would remove when DryRun is set:
// Records events through sequence Through, leaving Bytes on disk.
// automation.HistoryPrune publishes it.
type PruneReport struct {
	Records int64
	Through int64
	Bytes   int64
	DryRun  bool
}

// Cutoff is the receive time, in Unix nanoseconds, before which events expire.
func (r Retention) Cutoff() int64 { return r.Now.Add(-r.Age).UnixNano() }

// Store policy written when a store gains the store_policy table.
const (
	// DefaultRetentionAge is the retained age of a new store policy and the
	// default age a prune keeps.
	DefaultRetentionAge = 7 * 24 * time.Hour
	// DefaultMaxBytes is the store byte budget of a new store policy and the
	// default budget a prune or recorder targets.
	DefaultMaxBytes int64 = 1 << 30
)
