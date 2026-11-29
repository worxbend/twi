package bootstrap

import (
	"context"

	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// The local history store openers over the SQLite adapter. An empty path is
// the default store in the state directory. Each returns a nil interface on
// failure: a nil *sqlite.Store would be a non-nil store.

// historyPath is path, or the default store when path is empty.
func (s localState) historyPath(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	return s.env.HistoryDB()
}

// openSQLiteHistoryReader opens the local history at path read-only.
func (s localState) openSQLiteHistoryReader(path string) (cli.HistoryReadStore, error) {
	path, err := s.historyPath(path)
	if err != nil {
		return nil, err
	}
	store, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// openSQLiteHistoryWriter opens, or creates, the local history at path as
// its one writer.
func (s localState) openSQLiteHistoryWriter(path string) (cli.HistoryWriteStore, error) {
	path, err := s.historyPath(path)
	if err != nil {
		return nil, err
	}
	store, err := sqlite.OpenWriter(path)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// openExistingSQLiteHistoryWriter opens the local history at path as its one
// writer; it never creates a store.
func (s localState) openExistingSQLiteHistoryWriter(ctx context.Context, path string) (cli.HistoryWriteStore, error) {
	path, err := s.historyPath(path)
	if err != nil {
		return nil, err
	}
	store, err := sqlite.OpenExistingWriterContext(ctx, path)
	if err != nil {
		return nil, err
	}
	return store, nil
}
