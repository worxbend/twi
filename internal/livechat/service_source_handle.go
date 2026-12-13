package livechat

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
)

// handle applies one service event. Only the event goroutine calls it. The
// recorder sees every event first, so capture never waits on the UI.
func (c *ServiceSource) handle(ctx context.Context, event chatservice.Event) {
	if c.recorder != nil {
		c.recorder.Offer(event)
	}
	switch event.Kind {
	case chatservice.EventReady:
		c.handleReady(ctx, event)
	case chatservice.EventGap:
		c.handleGap(ctx, event)
	case chatservice.EventMalformed:
		c.counters.malformed.Add(event.Skipped)
	case chatservice.EventFailed:
		c.emitState(ctx, ConnectionState{Status: ConnectionFailed, Detail: SafeDetail(event.Err), Err: credentialSafeError(event.Err), At: event.At})
	case chatservice.EventUnavailable:
		c.emitState(ctx, ConnectionState{Status: ConnectionFailed, Channel: event.Channel, Detail: event.Reason, At: event.At})
	case chatservice.EventReceived:
		c.handleReceived(ctx, event)
	}
}

// handleReady marks a channel ready and reports it joined.
func (c *ServiceSource) handleReady(ctx context.Context, event chatservice.Event) {
	c.mu.Lock()
	c.gen.readyChannels[twitch.ChannelKey(event.Channel)] = true
	c.mu.Unlock()
	c.emitState(ctx, c.joinedState(event.Channel, event.At))
}

func (c *ServiceSource) handleReceived(ctx context.Context, event chatservice.Event) {
	switch e := event.Twitch; e.Kind {
	case twitch.EventConnection:
		c.emitState(ctx, stateFromConnectionEvent(e.Connection))
	case twitch.EventRoomState, twitch.EventChannelReady:
		c.markRoomReady(ctx, e.RoomState.Channel, event.At)
	default:
		c.deliverTwitchEvent(ctx, e)
	}
}

// markRoomReady reports the channel joined on its first room state.
func (c *ServiceSource) markRoomReady(ctx context.Context, room string, at time.Time) {
	channel := twitch.ChannelKey(room)
	c.mu.Lock()
	alreadyReady := c.gen.readyChannels[channel]
	c.gen.readyChannels[channel] = true
	c.mu.Unlock()
	if !alreadyReady {
		c.emitState(ctx, c.joinedState(channel, at))
	}
}

func (c *ServiceSource) joinedState(channel string, at time.Time) ConnectionState {
	return ConnectionState{Status: ConnectionConnected, Channel: channel, Detail: "joined Twitch " + string(c.transport), At: at}
}

// deliverTwitchEvent offers e to its UI stream. A full message or moderation
// stream counts a drop; user states and memberships drop silently.
func (c *ServiceSource) deliverTwitchEvent(ctx context.Context, e twitch.Event) {
	switch e.Kind {
	case twitch.EventMessage:
		c.deliverMessage(ctx, e.Message)
	case twitch.EventNotice:
		c.deliverMessage(ctx, messageFromNotice(e.Notice))
	case twitch.EventUserNotice:
		c.deliverMessage(ctx, messageFromUserNotice(e.UserNotice))
	case twitch.EventModeration:
		if c.streams.moderations.deliver(ctx, e.Moderation) {
			c.counters.dropped.Add(1)
		}
	case twitch.EventUserState:
		offer(c.streams.users, e.UserState)
	case twitch.EventMembership:
		offer(c.streams.memberships, e.Membership)
	}
}

// deliverMessage counts a message the full stream refused. Cancellation is
// shutdown, not a drop.
func (c *ServiceSource) deliverMessage(ctx context.Context, message twitch.ChatMessage) {
	if !offer(c.streams.messages, message) && ctx.Err() == nil {
		c.counters.dropped.Add(1)
	}
}

// handleGap counts an EventGap's loss. A gap that ends coverage forgets
// readiness and reports the capture as reconnecting.
func (c *ServiceSource) handleGap(ctx context.Context, event chatservice.Event) {
	coverageEnded := event.Gap.InvalidatesReadiness()
	if coverageEnded {
		c.mu.Lock()
		clear(c.gen.readyChannels)
		c.mu.Unlock()
	}
	c.counters.dropped.Add(event.Lost)
	status := ConnectionConnected
	if coverageEnded {
		status = ConnectionReconnecting
	}
	c.emitState(ctx, ConnectionState{Status: status, Detail: "capture gap: " + string(event.Gap), At: event.At})
}
