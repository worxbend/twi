// Package app owns the terminal UI model.
//
// It contains the Bubble Tea update/view state, per-channel chat state,
// command palette, local filters, inspect/reply behavior and the --mock chat
// source. It reads chat through livechat.Source and the optional capability
// interfaces declared in internal/app/widget/chat.go; the live and history
// sources live in internal/livechat. It must not depend on concrete Twitch transport types or
// perform blocking network or filesystem work from View. Tests use the
// scripted livechattest.Fake.
package app
