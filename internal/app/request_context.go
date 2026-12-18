package app

import (
	"context"
	"time"
)

// twitchRequestTimeout bounds a single Twitch API call made from the shell.
//
// Every such call happens inside a Bubble Tea command, which is a goroutine
// whose only job is to deliver one message back to the update loop. Without a
// deadline a stalled connection leaves that goroutine parked forever: the
// message never arrives, the feature it backs stays blank with no error, and
// the goroutine survives until the process exits.
const twitchRequestTimeout = 5 * time.Second

// reconnectTimeout bounds a manual reconnect. It matches the CLI's
// dataflags.DefaultConnectTimeout: a reconnect tears the session down and starts a
// whole new one, joining every channel, so it is not one API call.
const reconnectTimeout = 30 * time.Second

// lifetimeContext returns the context that is cancelled when the shell exits.
// newShellModel sets it, so it is never nil.
func lifetimeContext(m shellModel) context.Context {
	return m.shellEnv.lifetime
}
