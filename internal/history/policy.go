package history

import "time"

// Capture and maintenance policy. The values are coupled: an open capture
// interval stays live across several missed heartbeats, and the WAL may
// grow to the maintenance reserve that writes keep free.
const (
	// HeartbeatInterval is how often a recorder marks its capture live.
	HeartbeatInterval = 2 * time.Second
	// heartbeatFreshness is the oldest heartbeat that still counts an open
	// capture interval as live. It spans at least three heartbeats.
	heartbeatFreshness = 15 * time.Second
	// maintenanceReserveBytes is the free disk an append requires, the WAL
	// size limit, and the slack over the byte budget a prune accepts.
	maintenanceReserveBytes = 4 << 20
	// reclaimPassLimit bounds the checkpoint and vacuum passes of one prune.
	reclaimPassLimit = 64
	// reclaimPageRows is how many of the oldest events one reclaim pass deletes.
	reclaimPageRows = 1024
	// maxPageSize is the largest page ReadThrough returns.
	maxPageSize = 1024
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
// output.HistoryPruneV1 publishes it.
type PruneReport struct {
	Records int64
	Through int64
	Bytes   int64
	DryRun  bool
}

// cutoff is the receive time, in Unix nanoseconds, before which events expire.
func (r Retention) cutoff() int64 { return r.Now.Add(-r.Age).UnixNano() }
