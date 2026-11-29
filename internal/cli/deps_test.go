package cli

import (
	"context"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/history/sqlite"
)

// testDependencies are the Dependencies newTestRunner wires. The chat UI
// gets no Twitch API features.
func testDependencies() Dependencies {
	deps := LegacyDependencies()
	deps.NewLiveClientOptions = func(config.Config, *credentials.Holder) app.ClientOptions { return app.ClientOptions{} }
	deps.OpenHistoryReader = sqliteHistory.openHistoryReader
	deps.OpenHistoryWriter = sqliteHistory.openHistoryWriter
	deps.OpenExistingHistoryWriter = sqliteHistory.openExistingHistoryWriter
	return deps
}

// sqliteHistory opens real SQLite history stores, as bootstrap does. Each
// opener returns a nil interface on failure, never a nil *sqlite.Store.
var sqliteHistory = historyDeps{
	openHistoryReader: func(path string) (HistoryReadStore, error) {
		store, err := sqlite.Open(path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
	openHistoryWriter: func(path string) (HistoryWriteStore, error) {
		store, err := sqlite.OpenWriter(path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
	openExistingHistoryWriter: func(ctx context.Context, path string) (HistoryWriteStore, error) {
		store, err := sqlite.OpenExistingWriterContext(ctx, path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
}
