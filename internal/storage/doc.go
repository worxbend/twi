// Package storage is twi's credential store: it persists the Twitch
// credentials that `twi login` saves, in the default store or in a named
// account store.
//
// Saved credentials are supported only on Go unix builds. Each store is one
// JSON file in a private directory: the file may be 0600 or stricter and the
// directory 0700 or stricter, with no setuid, setgid or sticky bits.
// Symlinks are rejected, opens never follow them, and a save replaces the
// file atomically. On other platforms saving is disabled, and credentials
// come from environment variables or a private config file.
//
// Migration is explicit only: login and setup save credentials after a user
// action, and secrets in config files or the environment are never copied
// into the store automatically.
//
// Named accounts are local store names, never paths. A name does not imply a
// Twitch login.
package storage
