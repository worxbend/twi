// Package irc implements twi's ChatClient port over Twitch's IRC interface.
//
// It owns everything about the wire: the connection behind one Connect,
// refreshing an OAuth token that Twitch rejects, Twitch's chat rate limits,
// and sanitizing outbound text. Its other half is normalization -- the
// client's single dispatch handler passes each parsed message that twi has
// an event for to normalizeMessage, which turns it into the Events and
// ChatMessages declared in the parent twitch package, so nothing above this
// package ever sees a third-party chat type.
//
// Connect does not reconnect. It replaces its session only after a login
// rejection that a token refresh can cure, at most maxAuthRefreshes times.
// Twitch's RECONNECT, socket loss and running out of refreshes end the
// event stream with a Disconnect event; reconnection policy belongs to
// internal/chatservice.
//
// The library is imported as gempir throughout, because this package is
// itself called irc and the two are easy to confuse otherwise.
package irc
