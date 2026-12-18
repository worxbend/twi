// Package bootstrap is twi's composition root: it builds the transports,
// Twitch API clients and stores, and hands them to the commands as
// cli.Dependencies. Only cmd/twi imports it, and cli never does (ADR 0011).
package bootstrap

import (
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/helix"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// Dependencies are the production adapters over environ, the KEY=value
// process environment the commands also read.
func Dependencies(environ []string) cli.Dependencies {
	w := newWiring(paths.FromEnviron(environ))
	return cli.Dependencies{
		NewReader:                 w.newDataReader,
		OpenDelivery:              w.newProducerDelivery,
		NewChatAuth:               w.newChatAuth,
		NewChatTransport:          w.liveIRCTransportFactory,
		NewLiveClientOptions:      newLiveClientOptions,
		NewTokenValidator:         newTokenValidator,
		Notifier:                  desktopSystemNotifier{},
		OpenHistoryReader:         w.openSQLiteHistoryReader,
		OpenHistoryWriter:         w.openSQLiteHistoryWriter,
		OpenExistingHistoryWriter: w.openExistingSQLiteHistoryWriter,
		OpenHistorySessions:       w.openSQLiteHistorySessions,
		BackupHistory:             w.backupSQLiteHistory,
		OpenCredentialStore:       openCredentialStore,
		ListAccounts:              storage.ListNamedAccounts,
	}
}

// wiring is what the adapters bootstrap builds share. env's state directory
// holds what twi shares with other local processes: refresh locks, send
// quotas and the default history store. One send-quota Store serves every
// client the process builds. endpoints and newIRCClient are the Twitch
// seams a test replaces.
type wiring struct {
	env          paths.Env
	quota        *sendquota.Store
	endpoints    twitchEndpoints
	newIRCClient func(irc.Config) (twitch.ChatClient, error)
}

// twitchEndpoints are the Twitch URLs the token managers and the producers
// call; an empty URL is Twitch's own. helix is the producers' Helix API base.
type twitchEndpoints struct {
	oauthToken, oauthValidate, helix string
}

func newWiring(env paths.Env) wiring {
	return wiring{env: env, quota: sendquota.NewEnvStore(env), newIRCClient: newIRCClient}
}

// newIRCClient is the IRC chat client over cfg.
func newIRCClient(cfg irc.Config) (twitch.ChatClient, error) {
	client, err := irc.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return client, nil
}

// newTokenValidator checks a token against Twitch for doctor and live chat.
func newTokenValidator() auth.TokenValidator {
	return helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{
		HTTPClient: &http.Client{Timeout: 2 * time.Second},
	})
}
