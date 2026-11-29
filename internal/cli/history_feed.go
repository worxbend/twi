package cli

import (
	"context"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
)

// openHistoryFeed opens the local history at path for the TUI's history
// source: a read-only store and one received-time tail query over the
// source's channels.
func openHistoryFeed(path string) livechat.HistoryOpener {
	return func(ctx context.Context, channels []string, tail int) (livechat.HistoryFeed, int64, error) {
		store, err := sqlite.Open(path)
		if err != nil {
			return nil, 0, err
		}
		query := history.Query{Channels: channels, Last: tail, AllEvents: true, AllowPartial: true, TimeField: history.TimeReceived}
		selection, err := store.TailBoundary(ctx, query)
		if err != nil {
			_ = store.Close()
			return nil, 0, err
		}
		query.Last = 0
		query.ChannelStarts = selection.Starts
		return &historyFeed{store: store, query: query}, selection.HighWater, nil
	}
}

// historyFeed adapts a history.Store and its tail query to
// livechat.HistoryFeed until history.Reader can become the port (T-102).
type historyFeed struct {
	store *sqlite.Store
	query history.Query
}

func (f *historyFeed) ReadThrough(ctx context.Context, after, through int64, limit int) ([]livechat.HistoryRecord, int64, error) {
	stored, next, err := f.store.ReadThrough(ctx, f.query, after, through, limit)
	return historyRecords(stored), next, err
}

func (f *historyFeed) ReadAfter(ctx context.Context, after int64, limit int) ([]livechat.HistoryRecord, int64, error) {
	stored, next, err := f.store.ReadAfter(ctx, f.query, after, limit)
	return historyRecords(stored), next, err
}

func (f *historyFeed) Refresh(ctx context.Context, record livechat.HistoryRecord) (livechat.HistoryRecord, bool, error) {
	current, visible, err := f.store.Refresh(ctx, history.StoredRecord(record), true)
	return livechat.HistoryRecord(current), visible, err
}

func (f *historyFeed) Captures(ctx context.Context) ([]livechat.HistoryCapture, error) {
	status, err := f.store.Status(ctx)
	if err != nil {
		return nil, err
	}
	captures := make([]livechat.HistoryCapture, 0, len(status.Captures))
	for _, capture := range status.Captures {
		captures = append(captures, livechat.HistoryCapture{Channel: capture.Channel, Healthy: capture.Healthy})
	}
	return captures, nil
}

func (f *historyFeed) Close() error { return f.store.Close() }

func historyRecords(stored []history.StoredRecord) []livechat.HistoryRecord {
	records := make([]livechat.HistoryRecord, len(stored))
	for i, record := range stored {
		records[i] = livechat.HistoryRecord(record)
	}
	return records
}
