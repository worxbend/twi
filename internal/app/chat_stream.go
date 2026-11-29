package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

type chatClientMessageMsg struct {
	message twitch.ChatMessage
	ok      bool
}

type chatClientConnectionStateMsg struct {
	state livechat.ConnectionState
	ok    bool
}

type chatClientMembershipMsg struct {
	membership twitch.MembershipEvent
	ok         bool
}

type chatClientUserStateMsg struct {
	state twitch.UserState
	ok    bool
}

type chatClientModerationMsg struct {
	event twitch.ModerationEvent
	ok    bool
}

type reconnectCompletedMsg struct {
	channel string
	err     error
}

// updateChatStream handles chat arriving from the connected client - or from
// the mock source the demo and the tests use - together with the connection,
// membership, user-state, and moderation events that travel beside it.
//
// Every one of these messages is delivered by a command that read a single
// value off a channel, so each handler asks for the next read and the stream
// keeps flowing. An ok of false means that channel closed and there is
// nothing further to listen for.
func (m *shellModel) updateChatStream(msg tea.Msg) (shellModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case mockIncomingMessageMsg:
		// A scheduled tick whose index no longer matches is stale (the mock
		// stream was restarted or rewound): ingesting it would duplicate the
		// message in chat without advancing the stream, so drop it.
		if msg.scheduled && msg.index != m.nextIncoming {
			return *m, nil, true
		}
		var cmds []tea.Cmd
		if msg.scheduled {
			m.nextIncoming++
			cmds = append(cmds, m.nextIncomingCommand())
		}
		cmds = append(cmds, m.ingestMessage(msg.message)...)
		m.clampScroll()
		model, cmd := m.withAsyncAssetCommands(cmds...)
		return model, cmd, true
	case chatClientMessageMsg:
		if !msg.ok {
			m.markStreamClosed("app.message_stream.closed", "chat message stream closed")
			return *m, nil, true
		}
		m.debugChatMessage("app.message.received", msg.message)
		cmds := m.ingestMessage(msg.message)
		cmds = append(cmds, m.nextClientMessageCommand())
		m.clampScroll()
		model, cmd := m.withAsyncAssetCommands(cmds...)
		return model, cmd, true
	case chatClientConnectionStateMsg:
		if !msg.ok {
			// A stream that closes after a deliberate disconnect is
			// expected, and the status already says so, so only an
			// unexpected close is worth reporting.
			if m.activeChannelState().status.Status != livechat.ConnectionClosed {
				m.markStreamClosed("app.connection_stream.closed", "connection state stream closed")
			}
			return *m, nil, true
		}
		m.channels.applyConnectionState(msg.state)
		m.debugConnectionState("app.connection_state.received", msg.state)
		cmd := m.nextConnectionStateCommand()
		return *m, cmd, true
	case chatClientMembershipMsg:
		// A closed membership stream is not a chat failure: Twitch simply
		// stops sending membership for busy channels. Stop listening and
		// leave the roster on its message-recency fallback.
		if !msg.ok {
			return *m, nil, true
		}
		m.applyMembershipEvent(msg.membership)
		cmd := m.nextClientMembershipCommand()
		return *m, cmd, true
	case chatClientUserStateMsg:
		if !msg.ok {
			return *m, nil, true
		}
		m.applyUserState(msg.state)
		cmd := m.nextClientUserStateCommand()
		return *m, cmd, true
	case chatClientModerationMsg:
		if !msg.ok {
			return *m, nil, true
		}
		m.applyModeration(msg.event)
		cmd := m.nextClientModerationCommand()
		return *m, cmd, true
	}
	return *m, nil, false
}

// markStreamClosed records that one of the background streams feeding the
// shell has ended. Nothing can be reconnected from here, so it updates the
// connection status the header shows and writes one debug line naming which
// stream stopped: event is the name that line is filed under, detail is the
// wording the user sees.
func (m *shellModel) markStreamClosed(event, detail string) {
	// Stream closures can arrive after their terminal failure through a separate
	// command. Preserve the actionable failure instead of replacing it with EOF.
	if state := m.activeChannelState().status; state.Status == livechat.ConnectionFailed || state.Status == livechat.ConnectionClosed {
		m.debugConnectionState(event, state)
		return
	}
	m.channels.applyConnectionState(livechat.ConnectionState{
		Status:  livechat.ConnectionDisconnected,
		Channel: m.activeChannelName(),
		Detail:  detail,
		At:      time.Now(),
	})
	m.debugConnectionState(event, m.activeChannelState().status)
}

// droppedMessageCount reports messages lost to a full buffer, or zero for a
// source that cannot drop (mock mode, test fakes).
func (m shellModel) droppedMessageCount() uint64 {
	counter, ok := m.services.client.(MessageDropCounter)
	if !ok {
		return 0
	}
	return counter.DroppedMessages()
}

// malformedNotificationCount reports notifications client's transport skipped
// as malformed, or zero for a source that cannot report them.
func malformedNotificationCount(client livechat.Source) uint64 {
	counter, ok := client.(MalformedNotificationCounter)
	if !ok {
		return 0
	}
	return counter.MalformedNotifications()
}

func (m shellModel) nextIncomingCommand() tea.Cmd {
	if m.nextIncoming >= len(m.incoming) {
		return nil
	}

	message := m.incoming[m.nextIncoming]
	index := m.nextIncoming
	return tea.Tick(mockIncomingDelay, func(time.Time) tea.Msg {
		return mockIncomingMessageMsg{
			message:   message,
			scheduled: true,
			index:     index,
		}
	})
}

// receiveCommand turns one of the channels the chat transport publishes on
// into a Bubble Tea command that reads a single value from it.
//
// Bubble Tea has no notion of a lasting subscription: a command runs once,
// returns one message, and the handler for that message asks for the next
// one. wrap builds that message out of the value received and out of ok,
// which is false once the channel has been closed and drained - that is how a
// handler learns the stream has ended. A nil channel produces no command,
// because there is nothing there to listen to.
func receiveCommand[T any](ch <-chan T, wrap func(value T, ok bool) tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		value, ok := <-ch
		return wrap(value, ok)
	}
}

// nextClientMessageCommand waits for the next chat message from the
// transport.
func (m shellModel) nextClientMessageCommand() tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	return receiveCommand(m.services.client.Messages(), func(message twitch.ChatMessage, ok bool) tea.Msg {
		return chatClientMessageMsg{message: message, ok: ok}
	})
}

// nextConnectionStateCommand waits for the transport's next report of whether
// it is connected.
func (m shellModel) nextConnectionStateCommand() tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	return receiveCommand(m.services.client.ConnectionStates(), func(state livechat.ConnectionState, ok bool) tea.Msg {
		return chatClientConnectionStateMsg{state: state, ok: ok}
	})
}

// nextClientMembershipCommand subscribes to JOIN/PART when the transport
// supports it. Transports that do not implement MembershipSource (mock mode,
// test fakes) simply never produce membership messages.
func (m shellModel) nextClientMembershipCommand() tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	source, ok := m.services.client.(MembershipSource)
	if !ok {
		return nil
	}
	return receiveCommand(source.Memberships(), func(membership twitch.MembershipEvent, ok bool) tea.Msg {
		return chatClientMembershipMsg{membership: membership, ok: ok}
	})
}

// nextClientUserStateCommand subscribes to USERSTATE when the transport
// supports it. Transports that do not implement UserStateSource (mock mode,
// test fakes) simply never produce these messages.
func (m shellModel) nextClientUserStateCommand() tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	source, ok := m.services.client.(UserStateSource)
	if !ok {
		return nil
	}
	return receiveCommand(source.UserStates(), func(state twitch.UserState, ok bool) tea.Msg {
		return chatClientUserStateMsg{state: state, ok: ok}
	})
}

// nextClientModerationCommand subscribes to moderation actions when the
// transport supports it. Transports that do not implement ModerationSource
// (mock mode, test fakes) simply never produce these messages.
func (m shellModel) nextClientModerationCommand() tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	source, ok := m.services.client.(ModerationSource)
	if !ok {
		return nil
	}
	return receiveCommand(source.Moderations(), func(event twitch.ModerationEvent, ok bool) tea.Msg {
		return chatClientModerationMsg{event: event, ok: ok}
	})
}
