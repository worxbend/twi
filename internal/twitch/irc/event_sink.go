package irc

import (
	"context"

	"github.com/worxbend/twi/internal/twitch"
)

// eventEmitter returns the sink that session callbacks and the maintenance
// goroutines emit through for one Connect.
//
// emit drops the oldest queued event rather than blocking when the
// consumer falls behind (see eventstream.Sink). This function runs on
// go-twitch-irc's parser goroutine, which is also the goroutine that
// answers PING: blocking here stops keepalives and Twitch closes the
// connection.
func (c *Client) eventEmitter(ctx context.Context) func(twitch.Event) {
	return func(event twitch.Event) {
		if event.Kind != twitch.EventConnection {
			c.lastEventAt.Store(c.now().UnixNano())
		}
		// Track registration state on the way past: Send has no other way to
		// know whether the socket is live.
		if event.Kind == twitch.EventConnection {
			switch event.Connection.Type {
			case twitch.ConnectionEventConnect:
				c.roles.reset()
				c.connected.Store(true)
			case twitch.ConnectionEventReconnect, twitch.ConnectionEventDisconnect:
				// A reconnect means the registered session is gone: until the
				// replacement completes registration, Send must not report a
				// queue into a buffer that may never flush as success.
				c.connected.Store(false)
				c.roles.reset()
			}
		}
		c.events.Emit(ctx, event)
	}
}
