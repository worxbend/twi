package cli

import (
	"context"

	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
)

// The local history store openers. They are cli's only use of the SQLite
// adapter, so T-132 can move them to bootstrap as one file.

// openHistoryReader opens the local history at path read-only.
func openHistoryReader(path string) (*sqlite.Store, error) { return sqlite.Open(path) }

// openHistoryWriter opens, or creates, the local history at path as its one
// writer.
func openHistoryWriter(path string) (*sqlite.Store, error) { return sqlite.OpenWriter(path) }

// openExistingHistoryWriter opens the local history at path as its one
// writer; it never creates a store.
func openExistingHistoryWriter(ctx context.Context, path string) (*sqlite.Store, error) {
	return sqlite.OpenExistingWriterContext(ctx, path)
}

// historySourceOpener opens the local history at path read-only for the chat
// UI's history source.
func historySourceOpener(path string) livechat.HistoryOpener {
	return func() (livechat.HistoryStore, error) {
		store, err := sqlite.Open(path)
		if err != nil {
			// A nil *sqlite.Store would be a non-nil HistoryStore.
			return nil, err
		}
		return store, nil
	}
}
