// Package broadcast is twi's model of the broadcaster-side Twitch metadata:
// channel information, stream markers, clips, followers, subscriptions,
// stream status, categories, user lookup and the channels a user follows or
// moderates.
//
// It holds the entities and the ports that fetch and act on them
// (ChannelManager, MarkerManager, ClipManager, FollowerLookup, StreamLookup
// and their siblings). Names follow Twitch Helix, the API that backs them;
// twitch/helix implements the ports. Like package twitch, this package has no
// way of talking to Twitch itself.
//
// Failures cross the boundary already classified: an adapter that learns a
// channel-scoped call failed reports a ChannelAPIReason, so callers ask
// IsMissingScope or IsNoVideoFound rather than matching on message text or on
// an HTTP status code this package never sees.
package broadcast
