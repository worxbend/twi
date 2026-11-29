// Package capture records observed chat into local history. One Recorder
// serves `twi record` and `twi chat --record-history`, so both write the same
// coverage and gap rows (ADR 0008 and its 2026-11-29 addendum).
package capture

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// Store is the history writer a Recorder drives. *sqlite.Store implements
// it. Calls never overlap: they come from the Recorder's run goroutine or
// from the one commit goroutine it waits for.
type Store interface {
	BeginCapture(ctx context.Context, channel, session string, transport automation.Transport, at time.Time) error
	EndCapture(ctx context.Context, session string, at time.Time, clean bool) error
	EndChannelCapture(ctx context.Context, channel, session string, at time.Time, clean bool) error
	AddGap(ctx context.Context, g history.Gap) error
	AppendBatch(ctx context.Context, records []automation.Record) ([]history.AppendResult, error)
	Heartbeat(ctx context.Context, session string, at time.Time) error
}

// Pruner applies a retention policy. *sqlite.Store implements it.
type Pruner interface {
	Prune(ctx context.Context, r history.Retention, dry bool) (history.PruneReport, error)
}

// Maintenance runs retention on the Recorder's run goroutine every Interval.
// A zero Retention.Now means the time of each run.
type Maintenance struct {
	Store     Pruner
	Retention history.Retention
	Interval  time.Duration
}

// Options tune a Recorder.
type Options struct {
	// SessionPrefix starts the capture session id ("tui-" for the chat UI).
	SessionPrefix string
	// Maintenance, when set, prunes the store while capture runs.
	Maintenance *Maintenance
}
