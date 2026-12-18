package cli

import (
	"context"
	"errors"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// errNotWired is what a network adapter returns when a test reaches it
// without replacing it: cli tests never dial Twitch.
var errNotWired = errors.New("test: adapter not wired")

// testDependencies are the Dependencies newTestRunner wires: real SQLite
// history, no Twitch API features in the chat UI, and network adapters that
// fail with errNotWired.
func testDependencies() Dependencies {
	return Dependencies{
		NewReader: func(config.Config, credentials.Resolution, ReaderRequest) (*chatservice.Service, error) {
			return nil, errNotWired
		},
		OpenDelivery: func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
			return nil, errNotWired
		},
		NewChatAuth: func(cfg config.Config, _ credentials.Resolution, _ credentials.SecretSink) *runtimeauth.Manager {
			// No validator or refresh: a test that reaches the network through it fails.
			return runtimeauth.New(runtimeauth.Config{Credentials: cfg.Twitch.TokenCredentials()})
		},
		NewChatTransport: func(config.Config, *runtimeauth.Manager, debuglog.Logger) livechat.ChatTransportFactory {
			return func(context.Context) (twitch.ChatClient, error) { return nil, errNotWired }
		},
		NewLiveClientOptions: func(config.Config, func() string) app.ClientOptions { return app.ClientOptions{} },
		NewTokenValidator: func() auth.TokenValidator {
			return twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{Err: errNotWired})
		},
		Notifier:                  stubSystemNotifier{},
		OpenHistoryReader:         sqliteHistory.openHistoryReader,
		OpenHistoryWriter:         sqliteHistory.openHistoryWriter,
		OpenExistingHistoryWriter: sqliteHistory.openExistingHistoryWriter,
		OpenHistorySessions:       sqliteHistory.openHistorySessions,
		BackupHistory:             sqliteHistory.backupHistory,
		OpenCredentialStore:       openFileCredentialStore,
		ListAccounts:              storage.ListNamedAccounts,
	}
}

// openFileCredentialStore opens the real credential file stores, as
// bootstrap does.
func openFileCredentialStore(env paths.Env, account string) (credentials.Store, error) {
	if account != "" {
		return storage.NewNamedCredentialStore(env, account)
	}
	return storage.NewDefaultCredentialStore(env)
}

// sqliteHistory opens real SQLite history stores, as bootstrap does. Each
// opener returns a nil interface on failure, never a nil *sqlite.Store.
var sqliteHistory = historyDeps{
	openHistoryReader: func(ctx context.Context, path string) (HistoryReadStore, error) {
		store, err := sqlite.OpenContext(ctx, path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
	openHistoryWriter: func(ctx context.Context, path string) (HistoryWriteStore, error) {
		store, err := sqlite.OpenWriterContext(ctx, path)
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
	openHistorySessions: func(ctx context.Context, path string) (HistorySessionStore, error) {
		store, err := sqlite.OpenContext(ctx, path)
		if err != nil {
			return nil, err
		}
		return sqlite.SessionReader{Store: store}, nil
	},
	backupHistory: sqlite.Backup,
}
