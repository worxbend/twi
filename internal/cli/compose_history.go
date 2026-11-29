package cli

import (
	"context"

	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
)

// The local history store openers. They are cli's only use of the SQLite
// adapter, so T-132 can move them to bootstrap as one file. Each returns a
// nil interface on failure: a nil *sqlite.Store would be a non-nil store.

// openSQLiteHistoryReader opens the local history at path read-only.
func openSQLiteHistoryReader(path string) (HistoryReadStore, error) {
	store, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// openSQLiteHistoryWriter opens, or creates, the local history at path as
// its one writer.
func openSQLiteHistoryWriter(path string) (HistoryWriteStore, error) {
	store, err := sqlite.OpenWriter(path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// openExistingSQLiteHistoryWriter opens the local history at path as its one
// writer; it never creates a store.
func openExistingSQLiteHistoryWriter(ctx context.Context, path string) (HistoryWriteStore, error) {
	store, err := sqlite.OpenExistingWriterContext(ctx, path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// historySourceOpener opens the local history at path read-only for the chat
// UI's history source.
func (d historyDeps) historySourceOpener(path string) livechat.HistoryOpener {
	return func() (livechat.HistoryStore, error) {
		store, err := d.openHistoryReader(path)
		if err != nil {
			// A nil HistoryReadStore must stay a nil HistoryStore.
			return nil, err
		}
		return store, nil
	}
}
