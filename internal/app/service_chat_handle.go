package app

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
)

// handle applies one service event. Only the event goroutine calls it.
func (c *ServiceChatSource) handle(ctx context.Context, event chatservice.Event) {
	switch event.Kind {
	case chatservice.EventReady:
		c.handleReady(ctx, event)
	case chatservice.EventGap:
		c.handleGap(ctx, event)
	case chatservice.EventMalformed:
		c.counters.malformed.Add(event.Skipped)
	case chatservice.EventFailed:
		c.emitState(ctx, ConnectionState{Status: ConnectionFailed, Detail: credentialSafeDetail(event.Err), Err: event.Err, At: event.At})
	case chatservice.EventUnavailable:
		c.emitState(ctx, ConnectionState{Status: ConnectionFailed, Channel: event.Channel, Detail: event.Reason, At: event.At})
	case chatservice.EventReceived:
		c.handleReceived(ctx, event)
	}
}

// handleReady marks a channel ready, opens its recorder coverage when it is
// captured and reports it joined.
func (c *ServiceChatSource) handleReady(ctx context.Context, event chatservice.Event) {
	c.mu.Lock()
	c.readyChannels[twitch.ChannelKey(event.Channel)] = true
	c.mu.Unlock()
	if c.recorder != nil && c.captureSelected(event.Channel) {
		if err := c.recorder.Ready(ctx, event.Channel, event.At); err != nil {
			c.recorder.Fail(err)
		}
	}
	c.emitState(ctx, c.joinedState(event.Channel, event.At))
}

func (c *ServiceChatSource) handleReceived(ctx context.Context, event chatservice.Event) {
	c.recordReceived(event)
	switch e := event.Twitch; e.Kind {
	case twitch.EventConnection:
		c.emitState(ctx, stateFromConnectionEvent(e.Connection))
	case twitch.EventRoomState, twitch.EventChannelReady:
		c.markRoomReady(ctx, e.RoomState.Channel, event.At)
	default:
		c.deliverTwitchEvent(ctx, e)
	}
}

// recordReceived submits the event when it maps to a record on a captured
// channel.
func (c *ServiceChatSource) recordReceived(event chatservice.Event) {
	if c.recorder == nil {
		return
	}
	record, ok := fromtwitch.Record(event.Twitch, event.At, c.transport)
	if !ok || !c.captureSelected(record.Channel.Login) {
		return
	}
	if err := c.recorder.Submit(record); err != nil {
		c.recorder.Fail(err)
	}
}

// markRoomReady records readiness on every room state of a captured channel,
// but reports the channel joined only the first time.
func (c *ServiceChatSource) markRoomReady(ctx context.Context, room string, at time.Time) {
	channel := twitch.ChannelKey(room)
	if c.recorder != nil && c.captureSelected(room) {
		if err := c.recorder.Ready(ctx, channel, at); err != nil {
			c.recorder.Fail(err)
		}
	}
	c.mu.Lock()
	alreadyReady := c.readyChannels[channel]
	c.readyChannels[channel] = true
	c.mu.Unlock()
	if !alreadyReady {
		c.emitState(ctx, c.joinedState(channel, at))
	}
}

func (c *ServiceChatSource) joinedState(channel string, at time.Time) ConnectionState {
	return ConnectionState{Status: ConnectionConnected, Channel: channel, Detail: "joined Twitch " + string(c.transport), At: at}
}

// deliverTwitchEvent offers e to its UI stream. A full message or moderation
// stream counts a drop; user states and memberships drop silently.
func (c *ServiceChatSource) deliverTwitchEvent(ctx context.Context, e twitch.Event) {
	switch e.Kind {
	case twitch.EventMessage:
		c.deliverMessage(ctx, e.Message)
	case twitch.EventNotice:
		c.deliverMessage(ctx, messageFromNotice(e.Notice))
	case twitch.EventUserNotice:
		c.deliverMessage(ctx, messageFromUserNotice(e.UserNotice))
	case twitch.EventModeration:
		if c.moderations.deliver(ctx, e.Moderation) {
			c.counters.dropped.Add(1)
		}
	case twitch.EventUserState:
		offer(c.users, e.UserState)
	case twitch.EventMembership:
		offer(c.memberships, e.Membership)
	}
}

// deliverMessage counts a message the full stream refused. Cancellation is
// shutdown, not a drop.
func (c *ServiceChatSource) deliverMessage(ctx context.Context, message twitch.ChatMessage) {
	if !offer(c.messages, message) && ctx.Err() == nil {
		c.counters.dropped.Add(1)
	}
}

// handleGap counts an EventGap's loss and records it. A gap that ends
// coverage forgets readiness and reports the capture as reconnecting.
func (c *ServiceChatSource) handleGap(ctx context.Context, event chatservice.Event) {
	coverageEnded := event.Gap.InvalidatesReadiness()
	if coverageEnded {
		c.mu.Lock()
		clear(c.readyChannels)
		c.mu.Unlock()
	}
	c.counters.dropped.Add(event.Lost)
	if c.recorder != nil {
		if coverageEnded {
			if err := c.recorder.Lost(ctx, event.At); err != nil {
				c.recorder.Fail(err)
			}
		} else if err := c.recorder.Loss(ctx, event.Since, event.At, event.Lost); err != nil {
			c.recorder.Fail(err)
		}
	}
	status := ConnectionConnected
	if coverageEnded {
		status = ConnectionReconnecting
	}
	c.emitState(ctx, ConnectionState{Status: status, Detail: "capture gap: " + string(event.Gap), At: event.At})
}
