package irc

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// connectionState is what the event stream tells Client about its session.
//
// connected tracks whether the IRC session has completed registration.
// go-twitch-irc's Say/Reply queue a line and return nothing, so this is
// the only way to tell a send that reached Twitch from one written into a
// buffer on a dead socket.
type connectionState struct {
	connected     atomic.Bool
	registrations atomic.Uint64
	lastEventAt   atomic.Int64
	malformed     atomic.Uint64
}

// MalformedLines counts lines from Twitch that the parser rejected, across
// every session of the Client. Each was skipped and logged as
// twitch.irc.malformed_line; the session kept reading. The count is
// diagnostic only: Client does not implement chatservice.MalformedReporter,
// so a skipped line raises no EventMalformed and shows only in the debug log.
func (s *connectionState) MalformedLines() uint64 { return s.malformed.Load() }

// observe tracks registration state from one event on its way past: Send
// has no other way to know whether the socket is live. Every connect,
// reconnect and disconnect also calls resetRoles, because roles proved on
// one session do not carry to the next.
func (s *connectionState) observe(event twitch.Event, now func() time.Time, resetRoles func()) {
	if event.Kind != twitch.EventConnection {
		s.lastEventAt.Store(now().UnixNano())
		return
	}
	switch event.Connection.Type {
	case twitch.ConnectionEventConnect:
		resetRoles()
		s.connected.Store(true)
	case twitch.ConnectionEventReconnect, twitch.ConnectionEventDisconnect:
		// A reconnect means the registered session is gone: until the
		// replacement completes registration, Send must not report a
		// queue into a buffer that may never flush as success.
		s.connected.Store(false)
		resetRoles()
	}
}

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
		c.connectionState.observe(event, c.now, c.roles.reset)
		c.events.Emit(ctx, event)
	}
}
