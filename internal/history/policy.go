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

// wallClock is the default Store clock: the current time in UTC.
func wallClock() time.Time { return time.Now().UTC() }

// fromNanos is the UTC time of a stored Unix nanosecond timestamp.
func fromNanos(n int64) time.Time { return time.Unix(0, n).UTC() }
