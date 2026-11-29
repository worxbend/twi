package livechat

import (
	"context"

	"github.com/worxbend/twi/internal/automation"
)

// HistoryRecord is one stored history record and its local sequence number.
type HistoryRecord struct {
	Seq    int64
	Record automation.Record
}

// HistoryCapture reports whether a recorder session is covering a channel.
type HistoryCapture struct {
	Channel string
	Healthy bool
}

// HistoryFeed reads one channel selection from a local history store: the
// subset of the history reader the history source uses. It keeps livechat
// free of the SQLite store until history's ports leave it (T-101 swaps this
// for history.Reader).
type HistoryFeed interface {
	// ReadThrough returns one page of records with after < seq <= through,
	// and the scan position the next page starts after.
	ReadThrough(ctx context.Context, after, through int64, limit int) ([]HistoryRecord, int64, error)
	// ReadAfter returns one page of records after after, up to the store's
	// current high-water mark, and the scan position the next page starts after.
	ReadAfter(ctx context.Context, after int64, limit int) ([]HistoryRecord, int64, error)
	// Refresh re-reads record under the current moderation state. visible
	// is false once the record is hidden.
	Refresh(ctx context.Context, record HistoryRecord) (current HistoryRecord, visible bool, err error)
	// Captures lists the store's recorder sessions.
	Captures(ctx context.Context) ([]HistoryCapture, error)
	Close() error
}

// HistoryOpener opens a feed over channels that starts tail records back in
// each channel. boundary is the sequence number the replay ends at.
type HistoryOpener func(ctx context.Context, channels []string, tail int) (feed HistoryFeed, boundary int64, err error)
