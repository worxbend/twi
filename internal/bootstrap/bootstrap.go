// Package bootstrap is twi's composition root: it builds the transports,
// Twitch API clients and stores, and hands them to the commands as
// cli.Dependencies. Only cmd/twi imports it, and cli never does (ADR 0011).
package bootstrap

import "github.com/worxbend/twi/internal/cli"

// Dependencies are the production adapters.
func Dependencies() cli.Dependencies {
	deps := cli.LegacyDependencies()
	deps.NewLiveClientOptions = newLiveClientOptions
	deps.OpenHistoryReader = openSQLiteHistoryReader
	deps.OpenHistoryWriter = openSQLiteHistoryWriter
	deps.OpenExistingHistoryWriter = openExistingSQLiteHistoryWriter
	return deps
}
