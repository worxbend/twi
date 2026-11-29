package app

import (
	"context"
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/livechat"
)

type reconnectingChatClient interface {
	Reconnect(context.Context) error
}

func requestReconnect(m *shellModel) tea.Cmd {
	channel := activeChannelName(*m)
	if m.reconnectInFlight {
		state := livechat.ConnectionState{
			Status:  livechat.ConnectionReconnecting,
			Channel: channel,
			Detail:  "manual reconnect already in progress",
			At:      time.Now(),
		}
		m.channels.applyConnectionState(state)
		debugConnectionState(*m, debugEventReconnectAlreadyInProgress, state)
		return nil
	}
	client, ok := m.services.client.(reconnectingChatClient)
	if !ok {
		state := activeChannelState(*m).status
		state.Channel = channel
		if state.Status == "" {
			state.Status = livechat.ConnectionDisconnected
		}
		state.Detail = "manual reconnect unavailable for this chat source"
		state.At = time.Now()
		m.channels.applyConnectionState(state)
		debugConnectionState(*m, debugEventReconnectUnavailable, state)
		return nil
	}
	m.reconnectInFlight = true
	state := livechat.ConnectionState{
		Status:  livechat.ConnectionReconnecting,
		Channel: channel,
		Detail:  "manual reconnect requested",
		At:      time.Now(),
	}
	m.channels.applyConnectionState(state)
	debugConnectionState(*m, debugEventReconnectRequested, state)
	lifetime := lifetimeContext(*m)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()

		return reconnectCompletedMsg{
			channel: channel,
			err:     client.Reconnect(ctx),
		}
	}
}

func onReconnectCompleted(m *shellModel, msg reconnectCompletedMsg) {
	m.reconnectInFlight = false
	channel := msg.channel
	if channel == "" {
		channel = activeChannelName(*m)
	}
	status, detail, keepPrevious := reconnectOutcome(msg.err)
	state := livechat.ConnectionState{Status: status}
	if keepPrevious {
		state = m.channels.statusOf(channel)
		if state.Status == "" {
			state.Status = status
		}
	}
	state.Channel = channel
	state.Detail = detail
	state.Err = msg.err
	state.At = time.Now()
	m.channels.applyConnectionState(state)
	debugConnectionState(*m, debugEventReconnectCompleted, state)
}

// reconnectOutcome maps a manual reconnect result to the status and detail
// the channel shows. keepPrevious means the source cannot reconnect at all,
// so the channel keeps its current status and status is only the fallback
// for a channel that has none.
func reconnectOutcome(err error) (status livechat.ConnectionStatus, detail string, keepPrevious bool) {
	switch {
	case err == nil:
		return livechat.ConnectionConnecting, "manual reconnect started; waiting for Twitch IRC", false
	case errors.Is(err, livechat.ErrReconnectUnavailable):
		return livechat.ConnectionDisconnected, "manual reconnect unavailable for this chat source", true
	case errors.Is(err, livechat.ErrReconnectInProgress):
		return livechat.ConnectionReconnecting, "manual reconnect already in progress", false
	case errors.Is(err, context.Canceled):
		return livechat.ConnectionDisconnected, "manual reconnect canceled; retry with ctrl+r", false
	default:
		return livechat.ConnectionFailed, "manual reconnect failed: " + livechat.SafeDetail(err) + "; retry with ctrl+r", false
	}
}
