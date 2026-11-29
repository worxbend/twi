package irc

import (
	"context"
	"errors"
	"strings"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// newSession builds a session whose callbacks feed this client. They run only
// inside the session's ConnectContext, which Connect reaches after it
// installs the emitter, so the emitter is always set by the time they fire.
// Callers that replace c.client hold c.mu.
func (c *Client) newSession(token string, channels []string) chatSession {
	var session chatSession
	session = c.ports.makeSession(c.username, token, channels,
		func() { c.onRegistered(session, c.emitter()) },
		func(message gempir.Message) { c.dispatch(session, c.emitter(), message) },
	)
	return session
}

// emitter is the event sink Connect installed.
func (c *Client) emitter() func(twitch.Event) { return *c.emit.Load() }

// onRegistered reports a completed IRC registration on session.
func (c *Client) onRegistered(session chatSession, emit func(twitch.Event)) {
	// Registration is the first moment Disconnect works on this session.
	// A Close that landed while it was still dialing found nothing open to
	// disconnect -- gempir reports "connection is not open" and Close
	// treats that as success -- so honor that Close now. Without this, the
	// session would stay connected with no reference able to close it.
	select {
	case <-c.done:
		_ = session.Disconnect()
		return
	default:
	}
	if c.registrations.Add(1) > 1 {
		at := c.now()
		if last := c.lastEventAt.Load(); last > 0 {
			at = time.Unix(0, last)
		}
		emit(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventReconnect, At: at, Reason: "IRC connection replaced; disconnected interval cannot be replayed"}})
	}
	emit(NormalizeConnect(c.now()))
}

// dispatch turns one message from session into at most one event. Most
// messages only need normalizing; three carry a side effect first.
func (c *Client) dispatch(session chatSession, emit func(twitch.Event), message gempir.Message) {
	switch message := message.(type) {
	case *gempir.WhisperMessage, *gempir.NamesMessage, *gempir.GlobalUserStateMessage:
		// twi has no event for these, so they never reach the stream.
		return
	case *gempir.UserStateMessage:
		c.observeOwnRoleFrom(session, *message)
	case *gempir.UserPartMessage:
		if strings.EqualFold(message.User, c.username) {
			c.observeOwnPart(message.Channel, emit)
		}
	case *gempir.NoticeMessage:
		// The adapter owns configured auth recovery. Readers only see terminal
		// authorization failure after refresh is unavailable or exhausted.
		if isAuthNoticeText(message.Message) && c.recovery.available() {
			return
		}
	}
	emit(normalizeMessage(message, c.now()))
}

// observeOwnPart forgets the role and releases the lease for a channel this
// account left. A lease that cannot be released ends the client.
func (c *Client) observeOwnPart(channel string, emit func(twitch.Event)) {
	c.roles.forget(twitch.ChannelKey(channel))
	c.mu.RLock()
	lease := c.channelLease
	c.mu.RUnlock()
	if lease == nil {
		return
	}
	bounded, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := lease.Remove(bounded, normalizeChannel(channel))
	cancel()
	if err != nil && !errors.Is(err, sendquota.ErrLeaseClosed) {
		emit(twitch.Event{Kind: twitch.EventError, Err: err})
		_ = c.Close()
	}
}
