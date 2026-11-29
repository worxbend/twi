package bootstrap

import (
	"context"

	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// The local history store openers over the SQLite adapter. Each returns a
// nil interface on failure: a nil *sqlite.Store would be a non-nil store.

// openSQLiteHistoryReader opens the local history at path read-only.
func openSQLiteHistoryReader(path string) (cli.HistoryReadStore, error) {
	store, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// openSQLiteHistoryWriter opens, or creates, the local history at path as
// its one writer.
func openSQLiteHistoryWriter(path string) (cli.HistoryWriteStore, error) {
	store, err := sqlite.OpenWriter(path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// openExistingSQLiteHistoryWriter opens the local history at path as its one
// writer; it never creates a store.
func openExistingSQLiteHistoryWriter(ctx context.Context, path string) (cli.HistoryWriteStore, error) {
	store, err := sqlite.OpenExistingWriterContext(ctx, path)
	if err != nil {
		return nil, err
	}
	return store, nil
}
