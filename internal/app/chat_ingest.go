package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/twitch"
)

// applyModeration applies event to its channel, or to the active one when
// the event names none. A channel that is not open has nothing to redact.
func (m *shellModel) applyModeration(event twitch.ModerationEvent) {
	channel := event.Channel
	if strings.TrimSpace(channel) == "" {
		channel = m.activeChannelName()
	}
	if state, open := m.channels.lookup(channel); open {
		m.timelines.ApplyModeration(&state.timeline, event)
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
	target.self = selfIdentity{badges: state.Badges, displayName: state.DisplayName, color: state.AuthorColor}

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

// enqueueMessage routes message to its channel and, for the active channel,
// hands it to the timeline rules. It returns the reveal timer to arm, if any.
func (m *shellModel) enqueueMessage(message twitch.ChatMessage) tea.Cmd {
	if state := m.channels.ensure(message.Channel); state != nil { // message arrival may open its channel
		state.timeline.removeLocalEcho(message.ID)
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
	if m.timelines.Ingest(&state.timeline, message, chatTimelineView{m}).RevealQueued {
		return m.scheduleRevealTick()
	}
	return nil
}

func (m shellModel) messageTargetsActiveChannel(message twitch.ChatMessage) bool {
	channel := twitch.NormalizeChannel(message.Channel)
	if channel == "" {
		channel = m.activeChannelName()
	}
	return twitch.ChannelKey(channel) == m.channels.active
}

func (m *shellModel) appendStaticMessage(message twitch.ChatMessage, preserveScrolledView bool) {
	state := m.channels.ensure(message.Channel) // callers pass an open channel's message: never creates
	if state == nil {
		state = m.activeChannelState()
	}
	if message.Channel == "" {
		message.Channel = state.name
	}
	var rows timeline.RowCounter = offscreenRows{}
	if preserveScrolledView {
		rows = chatTimelineView{m}
	}
	m.timelines.Settle(&state.timeline, message, rows)
}

// chatTimelineView is the active channel's chat pane as the timeline rules
// see it: its row count and how it renders a message.
type chatTimelineView struct{ m *shellModel }

func (v chatTimelineView) RowCount() int { return v.m.chatRowCount(v.m.layout()) }

func (v chatTimelineView) RenderRows(message twitch.ChatMessage) []render.Row {
	width := v.m.chatMessageContentWidth(v.m.layout())
	return render.Rows(message, v.m.messageRenderOptions(width, message, v.m.continuesActiveGroup(message)))
}

// offscreenRows measures a timeline that is not on screen. It counts no
// rows, so settling into that timeline leaves its scroll offset alone, as
// applyMessage leaves a background channel's.
type offscreenRows struct{}

func (offscreenRows) RowCount() int { return 0 }
