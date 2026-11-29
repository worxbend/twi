// Package twitch is twi's model of Twitch chat: the things a chat client
// deals in, and the interfaces through which it reaches them.
//
// It holds the entities -- a ChatMessage and its badges, emotes and
// fragments; the Events a chat session produces; channel names and send
// receipts -- together with the chat ports: ChatClient, ChannelJoiner and
// their siblings. Broadcast metadata (channel info, markers, clips,
// followers) lives in package broadcast, and token identity in package auth.
//
// It deliberately contains no way of talking to Twitch. There is no HTTP
// client here, no IRC library, and no OAuth exchange; this package does not
// import any of them, and a test enforces that. Those live in adapters
// beside it:
//
//   - twitch/helix implements the broadcast ports over the Twitch Helix HTTP
//     API.
//   - twitch/irc implements ChatClient over Twitch's IRC interface, and
//     normalizes what the wire delivers into the Events above.
//
// Dependencies point inward: the adapters import this package, never the
// other way round, and internal/cli is the only place that knows which
// adapter is wired to which port. That is what lets internal/render and
// internal/app -- which draw chat and drive the UI -- be written against the
// model alone, compile without any of Twitch's transport machinery, and be
// tested without a network.
//
// Failures cross the boundary already classified. An adapter that learns
// Twitch rejected the credentials joins ErrAuthFailed onto the error, so
// callers ask IsAuthError rather than matching on message text or on an HTTP
// status code this package never sees.
//
// # Files by subdomain
//
// Each root file holds one subdomain, so a file name answers where a rule
// lives:
//
//   - chat_session.go: the chat ports, ChatClient and ChannelJoiner, and the
//     OutboundMessage a session sends.
//   - chat_event.go: Event, EventKind and every payload a session reports
//     (notices, room and user state, moderation, membership, connection).
//   - chat_message.go: ChatMessage and its author identity, Provenance,
//     fragments, badges, emotes, replies, AssetRef and AssetKind,
//     IsMentionRune and MaxChatMessageRunes.
//   - chat_asset.go: emote and badge metadata and their image URL choice.
//   - emote_cdn.go: the Twitch static emote CDN URL, built and parsed.
//   - channel_name.go: channel login rules, Channel and the joined-channel cap.
//   - role.go: a chatter's Role, derived from badge sets.
//   - send_receipt.go: SendReceipt and the send outcome errors.
//   - credentials.go: the "oauth:" token-form rules shared by the adapters.
//   - errors.go: ErrAuthFailed and IsAuthError, the safe error wrapper, the
//     errors for a send twi refuses locally, and EventDropCounter.
//
// Promote a subdomain to a subpackage only when it passes about 600 lines.
package twitch
