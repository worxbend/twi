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
	"github.com/worxbend/twi/internal/twitch/helix"
)

// Dependencies are the production adapters over environ, the KEY=value
// process environment the commands also read.
func Dependencies(environ []string) cli.Dependencies {
	state := newLocalState(paths.FromEnviron(environ))
	return cli.Dependencies{
		NewReader:                 state.newDataReader,
		OpenDelivery:              state.newProducerDelivery,
		NewChatTransport:          state.liveIRCTransportFactory,
		NewLiveClientOptions:      newLiveClientOptions,
		NewTokenValidator:         newTokenValidator,
		Notifier:                  desktopSystemNotifier{},
		OpenHistoryReader:         state.openSQLiteHistoryReader,
		OpenHistoryWriter:         state.openSQLiteHistoryWriter,
		OpenExistingHistoryWriter: state.openExistingSQLiteHistoryWriter,
	}
}

// localState is what twi shares with other local processes through env's
// state directory: refresh locks, send quotas and the default history
// store. One send-quota Store serves every client the process builds.
type localState struct {
	env   paths.Env
	quota *sendquota.Store
}

func newLocalState(env paths.Env) localState {
	return localState{env: env, quota: sendquota.NewEnvStore(env)}
}

// newTokenValidator checks a token against Twitch for doctor and live chat.
func newTokenValidator() auth.TokenValidator {
	return helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{
		HTTPClient: &http.Client{Timeout: 2 * time.Second},
	})
}
