// Package helix implements twi's Twitch ports over the Helix HTTP API.
//
// Each adapter here -- ChannelsClient, ClipsClient, StreamsClient and the
// rest -- implements a port its consumer declares, mostly in internal/broadcast
// and internal/auth, and internal/bootstrap is the only production code that
// names these types: the rest of twi holds the port, not the implementation,
// so a different backend or a fake substitutes without touching a line of it.
//
// The HTTP plumbing every adapter shares -- the client, the Client-Id and
// bearer headers, bounded response reads, and turning a non-2xx answer into a
// redacted, classified error -- lives once on transport rather than in each
// adapter.
package helix
