// Package widget provides reusable terminal UI building blocks shared by the
// shell in internal/app.
//
// It owns small presentation primitives and state helpers that do not need
// access to shellModel: styled text runs and line-span rendering, the status
// bar, the help bar, the theme picker page, the @mention strip, pane
// geometry, filter-list and line-editor state, keymap bindings, clip command
// parsing, the activity log, system notification throttling, Helix error
// redaction, and asynchronous preference persistence.
//
// Per ADR 0011, widget sits in the L4 presentation layer alongside
// internal/app. It must never import internal/app, internal/cli, storage,
// output, SQLite, or concrete Twitch transport adapters (irc, helix,
// eventsub), and its rendering helpers must stay pure without blocking I/O.
package widget
