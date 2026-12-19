// Package capture records observed chat into local history. One Recorder
// serves `twi record` and `twi chat --record-history`, so both write the same
// coverage and gap rows (ADR 0008 and its 2026-11-29 addendum).
package capture

import (
	"time"

	"github.com/worxbend/twi/internal/history"
)

// Maintenance runs retention on the Recorder's run goroutine every Interval.
// A zero Retention.Now means the time of each run.
type Maintenance struct {
	Store     history.Pruner
	Retention history.Retention
	Interval  time.Duration
}

// Options tune a Recorder.
type Options struct {
	// SessionPrefix starts the capture session id ("tui-" for the chat UI).
	SessionPrefix string
	// AllowEmptySelection lets a recorder start with no channels and capture
	// channels joined at runtime (used by live IRC `twi chat`).
	AllowEmptySelection bool
	// Maintenance, when set, prunes the store while capture runs.
	Maintenance *Maintenance
}
