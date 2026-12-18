package history

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// Reader reads stored records in sequence order (ADR 0008). Readers above
// the store (replay, the TUI history source) depend on it, not on Store.
type Reader interface {
	// HighWater is the newest sequence the store ever assigned.
	HighWater(ctx context.Context) (int64, error)
	// ReadThrough returns one page of q's records with after < seq <= high
	// and the scan position the next page starts after.
	ReadThrough(ctx context.Context, q Query, after, high int64, limit int) ([]StoredRecord, int64, error)
	// ReadAfter is ReadThrough up to the current high-water mark.
	ReadAfter(ctx context.Context, q Query, after int64, limit int) ([]StoredRecord, int64, error)
	// Refresh re-reads r under the current moderation state; visible is
	// false once r is hidden from a reader that did not ask for all events.
	Refresh(ctx context.Context, r StoredRecord, all bool) (current StoredRecord, visible bool, err error)
	// TailBoundary finds where q's last q.Last messages start per channel.
	TailBoundary(ctx context.Context, q Query) (TailSelection, error)
	// ValidatePosition reports ErrCursorExpired unless the store still
	// serves seq.
	ValidatePosition(ctx context.Context, seq int64) error
	// UUID is the store identity cursors and checkpoints carry.
	UUID() string
	Close() error
}

// CoverageReader answers whether recorders covered the channels a reader
// selects; a gap in coverage is ErrIncomplete.
type CoverageReader interface {
	// CheckCoverage reports ErrIncomplete unless capture intervals cover
	// every channel from start to end without a gap.
	CheckCoverage(ctx context.Context, channels []string, start, end time.Time) error
	// CoverageStarts is the observation time from which each channel's
	// records after after must be covered; a quiet channel starts at its
	// capture start.
	CoverageStarts(ctx context.Context, channels []string, after int64) (map[string]time.Time, error)
	// CheckRetention reports ErrIncomplete when retention may have removed
	// records q selects.
	CheckRetention(ctx context.Context, q Query) error
	// Healthy reports ErrIncomplete unless a live recorder covers every
	// channel at at.
	Healthy(ctx context.Context, channels []string, at time.Time) error
}

// CaptureWriter persists observed records, the capture coverage that vouches
// for them and the gaps in it. It is what capture.Recorder drives; its calls
// never overlap.
type CaptureWriter interface {
	AppendBatch(ctx context.Context, records []automation.Record) ([]AppendResult, error)
	BeginCapture(ctx context.Context, channel, session string, transport automation.Transport, at time.Time) error
	Heartbeat(ctx context.Context, session string, at time.Time) error
	EndCapture(ctx context.Context, session string, at time.Time, clean bool) error
	EndChannelCapture(ctx context.Context, channel, session string, at time.Time, clean bool) error
	AddGap(ctx context.Context, g Gap) error
}

// Pruner applies a retention policy.
type Pruner interface {
	Prune(ctx context.Context, r Retention, dry bool) (PruneReport, error)
}

// Writer is the store's one writer: capture, retention and Close.
type Writer interface {
	CaptureWriter
	Pruner
	Close() error
}
