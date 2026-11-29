// Package bootstrap is twi's composition root: it builds the transports,
// Twitch API clients and stores, and hands them to the commands as
// cli.Dependencies. Only cmd/twi imports it, and cli never does (ADR 0011).
package bootstrap

import (
	"net/http"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/twitch/helix"
)

// Dependencies are the production adapters.
func Dependencies() cli.Dependencies {
	deps := cli.LegacyDependencies()
	deps.NewReader = newDataReader
	deps.OpenDelivery = newProducerDelivery
	deps.NewChatTransport = liveIRCTransportFactory
	deps.NewLiveClientOptions = newLiveClientOptions
	deps.NewTokenValidator = newTokenValidator
	deps.OpenHistoryReader = openSQLiteHistoryReader
	deps.OpenHistoryWriter = openSQLiteHistoryWriter
	deps.OpenExistingHistoryWriter = openExistingSQLiteHistoryWriter
	return deps
}

// newTokenValidator checks a token against Twitch for doctor and live chat.
func newTokenValidator() auth.TokenValidator {
	return helix.NewOAuthTokenValidator(helix.OAuthTokenValidatorConfig{
		HTTPClient: &http.Client{Timeout: 2 * time.Second},
	})
}
