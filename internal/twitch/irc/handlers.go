package irc

import (
	"context"
	"log/slog"
	"strings"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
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
	// A Close that landed while it was still dialing had no socket to
	// close, and Close treats that as success, so honor that Close now.
	// Without this, the session would stay connected with no reference able
	// to close it.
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
// messages only need normalizing; three carry a side effect first, and a
// malformed line is only counted and logged.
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
	case *malformedLine:
		c.malformed.Add(1)
		c.logger.Log(context.Background(), "twitch.irc.malformed_line", slog.String("prefix", message.prefix))
		return
	case *gempir.NoticeMessage:
		// The adapter owns configured auth recovery. Readers only see terminal
		// authorization failure after refresh is unavailable or exhausted.
		if isAuthNoticeText(message.Message) && c.recovery.available() {
			return
		}
	}
	emit(normalizeMessage(message, c.now()))
}

// observeOwnPart forgets the role for a channel this account left and queues
// its lease release for the maintenance goroutine, which ends the client if
// the release fails. A full queue means releases are stuck behind the lease,
// which ends the client the same way.
func (c *Client) observeOwnPart(channel string, emit func(twitch.Event)) {
	c.roles.forget(twitch.ChannelKey(channel))
	c.mu.RLock()
	lease := c.channelLease
	c.mu.RUnlock()
	if lease == nil || lease.queueRemove(normalizeChannel(channel)) {
		return
	}
	emit(twitch.Event{Kind: twitch.EventError, Err: errLeaseReleaseStuck})
	_ = c.stop()
}
