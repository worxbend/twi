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

// onChatMessage folds one chat message from the connected source into the
// shell and asks for the next one.
//
// Every chat-stream message is delivered by a command that read a single
// value off a channel, so each handler asks for the next read and the stream
// keeps flowing. An ok of false means that channel closed and there is
// nothing further to listen for.
func (m *shellModel) onChatMessage(msg chatClientMessageMsg) tea.Cmd {
	if !msg.ok {
		m.markStreamClosed(debugEventMessageStreamClosed, "chat message stream closed")
		return nil
	}
	m.debugChatMessage(debugEventMessageReceived, msg.message)
	cmds := m.ingestMessage(msg.message)
	cmds = append(cmds, m.nextClientMessageCommand())
	m.after.refreshActiveChannel()
	return tea.Batch(cmds...)
}

// onConnectionState records the transport's report of whether it is
// connected and asks for the next one.
func (m *shellModel) onConnectionState(msg chatClientConnectionStateMsg) tea.Cmd {
	if !msg.ok {
		// A stream that closes after a deliberate disconnect is
		// expected, and the status already says so, so only an
		// unexpected close is worth reporting.
		if m.activeChannelState().status.Status != livechat.ConnectionClosed {
			m.markStreamClosed(debugEventConnectionStreamClosed, "connection state stream closed")
		}
		return nil
	}
	m.channels.applyConnectionState(msg.state)
	m.debugConnectionState(debugEventConnectionStateReceived, msg.state)
	return m.nextConnectionStateCommand()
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
	source, ok := m.services.client.(ModerationSource)
	if !ok {
		return nil
	}
	return receiveCommand(source.Moderations(), func(event twitch.ModerationEvent, ok bool) tea.Msg {
		return chatClientModerationMsg{event: event, ok: ok}
	})
}
