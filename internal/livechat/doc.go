// Package livechat feeds the terminal UI with chat. It holds the Source and
// Sender ports the UI reads and sends through, the optional capabilities a
// source may add (ChannelJoiner, ModerationSource and the like), their value
// types, and the adapters that implement them over chatservice and local
// history.
//
// livechat sits in the application layer (ADR 0011). It never imports the
// UI (internal/app, render, theme, animation, charm.land), the SQLite
// history adapter, or the Twitch irc, helix and eventsub adapters.
package livechat
