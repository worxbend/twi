package livechat

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// HistoryStore is the local history a HistorySource reads: stored records in
// sequence order, and whether a recorder still covers a channel.
type HistoryStore interface {
	TailBoundary(ctx context.Context, q history.Query) (history.TailSelection, error)
	ReadThrough(ctx context.Context, q history.Query, after, high int64, limit int) ([]history.StoredRecord, int64, error)
	ReadAfter(ctx context.Context, q history.Query, after int64, limit int) ([]history.StoredRecord, int64, error)
	Refresh(ctx context.Context, r history.StoredRecord, all bool) (current history.StoredRecord, visible bool, err error)
	// Healthy reports history.ErrIncomplete unless a live recorder covers
	// every channel at at.
	Healthy(ctx context.Context, channels []string, at time.Time) error
	Close() error
}

// HistoryOpener opens the local history store read-only.
type HistoryOpener func() (HistoryStore, error)

// historyFeed is a source's selection over its store: the tail query it
// replays up to its boundary and then follows.
type historyFeed struct {
	store HistoryStore
	query history.Query
}

// openHistoryFeed opens the store and selects the last tail records of each
// channel by receive time. boundary is the sequence number the replay ends at.
func openHistoryFeed(ctx context.Context, open HistoryOpener, channels []string, tail int) (feed historyFeed, boundary int64, err error) {
	if open == nil {
		return historyFeed{}, 0, errors.New("history attachment requires store opener")
	}
	store, err := open()
	if err != nil {
		return historyFeed{}, 0, err
	}
	if store == nil {
		return historyFeed{}, 0, errors.New("history opener returned nil store")
	}
	query := history.Query{Channels: channels, Last: tail, AllEvents: true, AllowPartial: true, TimeField: history.TimeReceived}
	selection, err := store.TailBoundary(ctx, query)
	if err != nil {
		_ = store.Close()
		return historyFeed{}, 0, err
	}
	query.Last = 0
	query.ChannelStarts = selection.Starts
	return historyFeed{store: store, query: query}, selection.HighWater, nil
}

// ReadThrough returns one page of records with after < seq <= through, and
// the scan position the next page starts after.
func (f historyFeed) ReadThrough(ctx context.Context, after, through int64, limit int) ([]history.StoredRecord, int64, error) {
	return f.store.ReadThrough(ctx, f.query, after, through, limit)
}

// ReadAfter returns one page of records after after, up to the store's
// current high-water mark, and the scan position the next page starts after.
func (f historyFeed) ReadAfter(ctx context.Context, after int64, limit int) ([]history.StoredRecord, int64, error) {
	return f.store.ReadAfter(ctx, f.query, after, limit)
}

// Refresh re-reads record under the current moderation state. visible is
// false once the record is hidden.
func (f historyFeed) Refresh(ctx context.Context, record history.StoredRecord) (current history.StoredRecord, visible bool, err error) {
	return f.store.Refresh(ctx, record, true)
}

// covered reports whether a live recorder covers channel now.
func (f historyFeed) covered(ctx context.Context, channel string) (bool, error) {
	err := f.store.Healthy(ctx, []string{channel}, time.Now())
	if errors.Is(err, history.ErrIncomplete) {
		return false, nil
	}
	return err == nil, err
}

func (f historyFeed) Close() error { return f.store.Close() }
