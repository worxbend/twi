package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// applyModeration redacts messages a moderator removed, rather than echoing
// the removal as a new chat line.
//
// Twitch's CLEARMSG carries the deleted message's text, and reprinting it
// would put the removed words back on screen - the opposite of what the
// moderator asked for, on a terminal that is often being streamed. The text
// stays in the debug log for after-the-fact review and nowhere else.
func (m *shellModel) applyModeration(event twitch.ModerationEvent) {
	channel := event.Channel
	if strings.TrimSpace(channel) == "" {
		channel = m.activeChannelName()
	}
	state, open := m.channels.lookup(channel)
	if !open {
		return
	}

	switch event.Type {
	case twitch.ModerationChatCleared:
		state.messages = nil
		state.activeOrder = nil
		state.activeMessages = make(map[string]twitch.ChatMessage)
		state.scrollOffset = 0
	case twitch.ModerationMessageDeleted:
		state.markMessageDeleted(func(msg twitch.ChatMessage) bool {
			return event.TargetMessageID != "" && msg.ID == event.TargetMessageID
		})
	case twitch.ModerationUserBanned, twitch.ModerationUserTimedOut:
		// A ban or timeout retroactively removes everything that user said,
		// which is what Twitch's own clients show and what a moderator means
		// by the action.
		target := strings.ToLower(strings.TrimSpace(event.TargetLogin))
		if target == "" {
			return
		}
		state.markMessageDeleted(func(msg twitch.ChatMessage) bool {
			return strings.ToLower(strings.TrimSpace(msg.AuthorLogin)) == target
		})
	}
}

// applyUserState records the authenticated user's own badges and identity for
// the target channel. Twitch re-sends USERSTATE after every message that user
// sends, so this stays current as roles change mid-session.
func (m *shellModel) applyUserState(state twitch.UserState) {
	channel := state.Channel
	if strings.TrimSpace(channel) == "" {
		channel = m.activeChannelName()
	}
	target, open := m.channels.lookup(channel)
	if !open {
		return
	}
	target.self.badges = state.Badges
	target.self.displayName = state.DisplayName
	target.self.color = state.AuthorColor

	// Feed the roster too, so the user's own role shows up in @mention
	// completion and author metadata like anyone else's.
	login := strings.TrimSpace(state.AuthorLogin)
	if login == "" {
		login = strings.TrimSpace(m.settings.identity.Login)
	}
	if login == "" {
		return
	}
	target.roster.observeMessage(twitch.ChatMessage{
		AuthorLogin: login,
		DisplayName: state.DisplayName,
		AuthorColor: state.AuthorColor,
		Badges:      state.Badges,
		Timestamp:   m.metricsNow(),
	})
	// observeMessage counts a message that was never sent; undo that so the
	// roster's message tally stays truthful.
	if entry, ok := target.roster.lookup(login); ok && entry.Messages > 0 {
		entry.Messages--
	}
}

// ingestMessage folds one arriving chat message into the shell: it queues the
// message for display, records it in the activity column, and raises a desktop
// notification if it is one of the system events worth interrupting for.
//
// Both message sources -- the mock chat used by `twi chat --mock` and the live
// transport -- ran these three steps inline in their own Update arm. Having
// them written twice meant a fourth step added to the live arm would silently
// not happen under --mock, which is the path least likely to be hand-tested.
//
// It returns the commands to batch rather than running them, because the
// caller has its own commands to add and the order they are batched in is the
// caller's business.
func (m *shellModel) ingestMessage(message twitch.ChatMessage) []tea.Cmd {
	var cmds []tea.Cmd
	if revealCmd := m.enqueueMessage(message); revealCmd != nil {
		cmds = append(cmds, revealCmd)
	}
	m.recordActivityFromMessage(message)
	if notificationCmd := m.maybeNotifyForSystemEvent(message); notificationCmd != nil {
		cmds = append(cmds, notificationCmd)
	}
	return cmds
}

func (m *shellModel) enqueueMessage(message twitch.ChatMessage) tea.Cmd {
	if state := m.channels.ensure(message.Channel); state != nil { // message arrival may open its channel
		state.removeLocalEcho(message.ID)
	}
	m.recordChatBytes(message)
	state, activeChannel := m.channels.applyMessage(message)
	if state == nil {
		return nil
	}
	if !activeChannel {
		return nil
	}
	message.Channel = state.name

	if state.scrollOffset > 0 {
		m.appendStaticMessage(message, true)
		return nil
	}

	layout := m.layout()
	rowWidth := m.chatMessageContentWidth(layout)

	revealID := m.nextRevealID(message)
	options := m.messageRenderOptions(rowWidth, message, m.continuesActiveGroup(message))
	result := state.revealQueue.Enqueue(revealID, render.Rows(message, options))
	m.completeReveals(state, result.Overflow)
	if result.Complete != nil {
		m.appendStaticMessage(message, false)
		return nil
	}
	if result.Queued {
		state.activeOrder = append(state.activeOrder, revealID)
		state.activeMessages[revealID] = message
		return m.scheduleRevealTick()
	}
	return nil
}

func (m shellModel) messageTargetsActiveChannel(message twitch.ChatMessage) bool {
	channel := twitch.NormalizeChannel(message.Channel)
	if channel == "" {
		channel = m.activeChannelName()
	}
	if m.channels == nil {
		return twitch.ChannelKey(channel) == twitch.ChannelKey(m.activeChannelName())
	}
	return twitch.ChannelKey(channel) == m.channels.active
}

func (m *shellModel) appendStaticMessage(message twitch.ChatMessage, preserveScrolledView bool) {
	state := m.channels.ensure(message.Channel) // callers pass an open channel's message: never creates
	if state == nil {
		state = m.activeChannelState()
	}
	beforeRows := 0
	if preserveScrolledView {
		beforeRows = m.chatRowCount(m.layout())
	}
	if message.Channel == "" {
		message.Channel = state.name
	}
	state.messages = append(state.messages, message)
	state.trimScrollback(m.channels.scrollbackLimit)
	if preserveScrolledView {
		state.scrollOffset = clampMin(state.scrollOffset+m.chatRowCount(m.layout())-beforeRows, 0)
	}
}
