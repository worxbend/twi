package app

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

type chatClientMessageMsg struct {
	message twitch.ChatMessage
	ok      bool
}

// chatMessageBatchLimit is how many ready chat messages one Update ingests.
// Each Update is followed by a full View, and the transport drops the newest
// message once its buffer is full, so a raid is read in chunks of this size
// instead of one command per message.
const chatMessageBatchLimit = 64

// chatClientMessageBatchMsg is one read from the live chat stream: the
// messages already waiting, at most chatMessageBatchLimit, and whether the
// stream is still open. ok is false when the stream closed, including when
// messages holds values read before that close.
type chatClientMessageBatchMsg struct {
	messages []twitch.ChatMessage
	ok       bool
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

// onChatMessage folds one chat message into the shell. Tests and any caller
// that already holds one message use it. The live read uses
// onChatMessageBatch so a burst does not cost one Update per message.
func onChatMessage(m *shellModel, msg chatClientMessageMsg) tea.Cmd {
	batch := chatClientMessageBatchMsg{ok: msg.ok}
	if msg.ok {
		batch.messages = []twitch.ChatMessage{msg.message}
	}
	return onChatMessageBatch(m, batch)
}

// onChatMessageBatch folds every message in msg into the shell, then asks
// for the scroll clamp and the emote lookups once. A batch that ends on a
// closed stream is not re-armed: there is nothing further to read.
func onChatMessageBatch(m *shellModel, msg chatClientMessageBatchMsg) tea.Cmd {
	if !msg.ok && len(msg.messages) == 0 {
		markStreamClosed(m, debugEventMessageStreamClosed, "chat message stream closed")
		return nil
	}
	var cmds []tea.Cmd
	for _, message := range msg.messages {
		debugChatMessage(*m, debugEventMessageReceived, message)
		cmds = append(cmds, ingestMessage(m, message)...)
	}
	if msg.ok {
		cmds = append(cmds, nextClientMessageCommand(*m))
	} else {
		markStreamClosed(m, debugEventMessageStreamClosed, "chat message stream closed")
	}
	if len(msg.messages) > 0 {
		m.after.refreshActiveChannel()
	}
	return tea.Batch(cmds...)
}

// onConnectionState records the transport's report of whether it is
// connected and asks for the next one.
func onConnectionState(m *shellModel, msg chatClientConnectionStateMsg) tea.Cmd {
	if !msg.ok {
		// A stream that closes after a deliberate disconnect is
		// expected, and the status already says so, so only an
		// unexpected close is worth reporting.
		if activeChannelState(*m).status.Status != livechat.ConnectionClosed {
			markStreamClosed(m, debugEventConnectionStreamClosed, "connection state stream closed")
		}
		return nil
	}
	m.channels.applyConnectionState(msg.state)
	debugConnectionState(*m, debugEventConnectionStateReceived, msg.state)
	return nextConnectionStateCommand(*m)
}

// markStreamClosed records that one of the background streams feeding the
// shell has ended. Nothing can be reconnected from here, so it updates the
// connection status the header shows and writes one debug line naming which
// stream stopped: event is the name that line is filed under, detail is the
// wording the user sees.
func markStreamClosed(m *shellModel, event, detail string) {
	// Stream closures can arrive after their terminal failure through a separate
	// command. Preserve the actionable failure instead of replacing it with EOF.
	if state := activeChannelState(*m).status; state.Status == livechat.ConnectionFailed || state.Status == livechat.ConnectionClosed {
		debugConnectionState(*m, event, state)
		return
	}
	m.channels.applyConnectionState(livechat.ConnectionState{
		Status:  livechat.ConnectionDisconnected,
		Channel: activeChannelName(*m),
		Detail:  detail,
		At:      time.Now(),
	})
	debugConnectionState(*m, event, activeChannelState(*m).status)
}

// droppedMessageCount reports messages lost to a full buffer, or zero for a
// source that cannot drop (mock mode, test fakes).
func droppedMessageCount(m shellModel) uint64 {
	counter, ok := m.services.client.(livechat.MessageDropCounter)
	if !ok {
		return 0
	}
	return counter.DroppedMessages()
}

// malformedNotificationCount reports notifications client's transport skipped
// as malformed, or zero for a source that cannot report them.
func malformedNotificationCount(client livechat.Source) uint64 {
	counter, ok := client.(livechat.MalformedNotificationCounter)
	if !ok {
		return 0
	}
	return counter.MalformedNotifications()
}

// receiveCommand turns a chat transport channel into a Bubble Tea command that
// reads one value, or returns nil when lifetime ends. A nil ch returns nil.
func receiveCommand[T any](lifetime context.Context, ch <-chan T, wrap func(value T, ok bool) tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	if lifetime == nil {
		lifetime = context.Background()
	}
	return func() tea.Msg {
		select {
		case value, ok := <-ch:
			return wrap(value, ok)
		case <-lifetime.Done():
			return nil
		}
	}
}

// receiveBatch reads up to max values from ch (blocking on the first value or
// lifetime cancellation, then draining ready values without blocking).
func receiveBatch[T any](lifetime context.Context, ch <-chan T, max int, wrap func([]T, bool) tea.Msg) tea.Cmd {
	if ch == nil {
		return nil
	}
	if lifetime == nil {
		lifetime = context.Background()
	}
	return func() tea.Msg {
		var first T
		var ok bool
		select {
		case first, ok = <-ch:
		case <-lifetime.Done():
			return nil
		}
		if !ok {
			return wrap(nil, false)
		}
		// Most wakeups find one value, so the batch is sized for a burst
		// only once a second value is ready.
		batch := []T{first}
		for len(batch) < max {
			select {
			case next, open := <-ch:
				if !open {
					return wrap(batch, false)
				}
				if len(batch) == 1 {
					batch = append(make([]T, 0, max), first)
				}
				batch = append(batch, next)
			default:
				return wrap(batch, true)
			}
		}
		return wrap(batch, true)
	}
}

func nextClientMessageCommand(m shellModel) tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	return receiveBatch(lifetimeContext(m), m.services.client.Messages(), chatMessageBatchLimit, func(messages []twitch.ChatMessage, ok bool) tea.Msg {
		return chatClientMessageBatchMsg{messages: messages, ok: ok}
	})
}

func nextConnectionStateCommand(m shellModel) tea.Cmd {
	if m.services.client == nil {
		return nil
	}
	return receiveCommand(lifetimeContext(m), m.services.client.ConnectionStates(), func(state livechat.ConnectionState, ok bool) tea.Msg {
		return chatClientConnectionStateMsg{state: state, ok: ok}
	})
}

func nextClientMembershipCommand(m shellModel) tea.Cmd {
	source, ok := m.services.client.(livechat.MembershipSource)
	if !ok {
		return nil
	}
	return receiveCommand(lifetimeContext(m), source.Memberships(), func(membership twitch.MembershipEvent, ok bool) tea.Msg {
		return chatClientMembershipMsg{membership: membership, ok: ok}
	})
}

func nextClientUserStateCommand(m shellModel) tea.Cmd {
	source, ok := m.services.client.(livechat.UserStateSource)
	if !ok {
		return nil
	}
	return receiveCommand(lifetimeContext(m), source.UserStates(), func(state twitch.UserState, ok bool) tea.Msg {
		return chatClientUserStateMsg{state: state, ok: ok}
	})
}

func nextClientModerationCommand(m shellModel) tea.Cmd {
	source, ok := m.services.client.(livechat.ModerationSource)
	if !ok {
		return nil
	}
	return receiveCommand(lifetimeContext(m), source.Moderations(), func(event twitch.ModerationEvent, ok bool) tea.Msg {
		return chatClientModerationMsg{event: event, ok: ok}
	})
}
