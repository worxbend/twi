package app

import (
	"context"
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"
)

type reconnectingChatClient interface {
	Reconnect(context.Context) error
}

// debugEventReconnectCompleted is logged for every terminal outcome of a
// manual reconnect (success and each failure flavor), hence its own const.
const debugEventReconnectCompleted = "app.reconnect.completed"

func (m *shellModel) requestReconnect() tea.Cmd {
	channel := m.activeChannelName()
	if m.reconnectInFlight {
		state := ConnectionState{
			Status:  ConnectionReconnecting,
			Channel: channel,
			Detail:  "manual reconnect already in progress",
			At:      time.Now(),
		}
		m.channels.applyConnectionState(state)
		m.debugConnectionState("app.reconnect.already_in_progress", state)
		return nil
	}
	client, ok := m.services.client.(reconnectingChatClient)
	if !ok {
		state := m.activeChannelState().status
		state.Channel = channel
		if state.Status == "" {
			state.Status = ConnectionDisconnected
		}
		state.Detail = "manual reconnect unavailable for this chat source"
		state.At = time.Now()
		m.channels.applyConnectionState(state)
		m.debugConnectionState("app.reconnect.unavailable", state)
		return nil
	}
	m.reconnectInFlight = true
	state := ConnectionState{
		Status:  ConnectionReconnecting,
		Channel: channel,
		Detail:  "manual reconnect requested",
		At:      time.Now(),
	}
	m.channels.applyConnectionState(state)
	m.debugConnectionState("app.reconnect.requested", state)
	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()

		return reconnectCompletedMsg{
			channel: channel,
			err:     client.Reconnect(ctx),
		}
	}
}

func (m *shellModel) completeReconnect(msg reconnectCompletedMsg) {
	m.reconnectInFlight = false
	channel := msg.channel
	if channel == "" {
		channel = m.activeChannelName()
	}
	if msg.err != nil {
		if errors.Is(msg.err, ErrReconnectUnavailable) {
			state := m.channels.statusOf(channel)
			state.Channel = channel
			if state.Status == "" {
				state.Status = ConnectionDisconnected
			}
			state.Detail = "manual reconnect unavailable for this chat source"
			state.Err = msg.err
			state.At = time.Now()
			m.channels.applyConnectionState(state)
			m.debugConnectionState(debugEventReconnectCompleted, state)
			return
		}
		if errors.Is(msg.err, ErrReconnectInProgress) {
			state := ConnectionState{
				Status:  ConnectionReconnecting,
				Channel: channel,
				Detail:  "manual reconnect already in progress",
				Err:     msg.err,
				At:      time.Now(),
			}
			m.channels.applyConnectionState(state)
			m.debugConnectionState(debugEventReconnectCompleted, state)
			return
		}
		if errors.Is(msg.err, context.Canceled) {
			state := ConnectionState{
				Status:  ConnectionDisconnected,
				Channel: channel,
				Detail:  "manual reconnect canceled; retry with ctrl+r",
				Err:     msg.err,
				At:      time.Now(),
			}
			m.channels.applyConnectionState(state)
			m.debugConnectionState(debugEventReconnectCompleted, state)
			return
		}
		state := ConnectionState{
			Status:  ConnectionFailed,
			Channel: channel,
			Detail:  "manual reconnect failed: " + credentialSafeDetail(msg.err) + "; retry with ctrl+r",
			Err:     msg.err,
			At:      time.Now(),
		}
		m.channels.applyConnectionState(state)
		m.debugConnectionState(debugEventReconnectCompleted, state)
		return
	}
	state := ConnectionState{
		Status:  ConnectionConnecting,
		Channel: channel,
		Detail:  "manual reconnect started; waiting for Twitch IRC",
		At:      time.Now(),
	}
	m.channels.applyConnectionState(state)
	m.debugConnectionState(debugEventReconnectCompleted, state)
}
