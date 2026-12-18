// Package cli parses twi's commands and runs their use cases over the ports in
// Dependencies, which internal/bootstrap builds.
//
// The package is responsible for redacting user-facing output, keeping mock and
// diagnostic paths credential-free by default, and mapping each outcome to an
// exit code. It constructs no transport, Twitch API client or store itself.
package cli
