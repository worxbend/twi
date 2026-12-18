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
func applyModeration(m *shellModel, event twitch.ModerationEvent) {
	channel := event.Channel
	if strings.TrimSpace(channel) == "" {
		channel = activeChannelName(*m)
	}
	if state, open := m.channels.lookup(channel); open {
		m.timelines.ApplyModeration(&state.timeline, event)
		refreshRevealRows(m, state, true)
		if state == activeChannelState(*m) {
			m.after.clampScroll = true
		}
	}
}

// applyUserState records the authenticated user's own badges and identity for
// the target channel. Twitch re-sends USERSTATE after every message that user
// sends, so this stays current as roles change mid-session.
func applyUserState(m *shellModel, state twitch.UserState) {
	channel := state.Channel
	if strings.TrimSpace(channel) == "" {
		channel = activeChannelName(*m)
	}
	target, open := m.channels.lookup(channel)
	if !open {
		return
	}
	target.self = selfIdentity{badges: state.Badges, displayName: state.DisplayName, color: state.AuthorColor}
	m.timelines.ApplyUserState(target.roster, state, m.settings.identity.Login, metricsNow(*m))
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
// caller's business. A message for a channel that is not open, one still in
// flight when the user closed it, is dropped.
func ingestMessage(m *shellModel, message twitch.ChatMessage) []tea.Cmd {
	if _, open := m.channels.lookup(message.Channel); !open && twitch.NormalizeChannel(message.Channel) != "" {
		return nil
	}
	var cmds []tea.Cmd
	if revealCmd := enqueueMessage(m, message); revealCmd != nil {
		cmds = append(cmds, revealCmd)
	}
	m.activity.RecordMessage(message)
	if notificationCmd := maybeNotifyForSystemEvent(m, message); notificationCmd != nil {
		cmds = append(cmds, notificationCmd)
	}
	return cmds
}

// enqueueMessage routes message to its channel and, for the active channel,
// hands it to the timeline rules. It returns the reveal timer to arm, if any.
func enqueueMessage(m *shellModel, message twitch.ChatMessage) tea.Cmd {
	// ensure opens nothing here: channels open only through the user (startup
	// list, channel picker, /channels), and ingestMessage drops a message for a
	// closed one. An unnamed message goes to the active channel.
	if state := m.channels.ensure(message.Channel); state != nil {
		noteMentionLogin(m, state)
		state.timeline.removeLocalEcho(message.ID)
	}
	recordChatBytes(m, message, m.now())
	state, activeChannel := m.channels.applyMessage(message)
	if state == nil {
		return nil
	}
	if !activeChannel {
		return nil
	}
	message.Channel = state.name
	// Motion off paints the settled row once. Queueing a reveal would render
	// the same message and discard it. A reader scrolled up still keeps their
	// place; at the tail there is no place to keep.
	if m.motion.off() {
		appendStaticMessage(m, message, state.timeline.scrollOffset > 0)
		return nil
	}
	if m.timelines.Ingest(&state.timeline, message, chatTimelineView{m}).RevealQueued {
		return scheduleRevealTick(m)
	}
	return nil
}

func messageTargetsActiveChannel(m shellModel, message twitch.ChatMessage) bool {
	channel := twitch.NormalizeChannel(message.Channel)
	if channel == "" {
		channel = activeChannelName(m)
	}
	return twitch.ChannelKey(channel) == m.channels.active
}

func appendStaticMessage(m *shellModel, message twitch.ChatMessage, preserveScrolledView bool) {
	state := m.channels.ensure(message.Channel) // callers pass an open channel's message: never creates
	if state == nil {
		state = activeChannelState(*m)
	}
	if message.Channel == "" {
		message.Channel = state.name
	}
	noteMentionLogin(m, state)
	var rows timeline.RowCounter = offscreenRows{}
	if preserveScrolledView {
		rows = chatTimelineView{m}
	}
	m.timelines.Settle(&state.timeline, message, rows)
}

// chatTimelineView is the active channel's chat pane as the timeline rules
// see it: its row count and how it renders a message.
type chatTimelineView struct{ m *shellModel }

func (v chatTimelineView) RowCount() int { return chatRowCount(*v.m, v.m.layout()) }

// renderRows is the shell's render.Rows. Tests replace it to count paints.
var renderRows = render.Rows

func (v chatTimelineView) RenderRows(message twitch.ChatMessage) []render.Row {
	width := chatMessageContentWidth(v.m.layout())
	continues := continuesActiveGroup(*v.m, message)
	opts := messageRenderOptions(*v.m, width, message, continues)
	rows := renderRows(message, opts)
	// The queue clones these rows for the animation. The cache keeps the
	// original so the settled paint does not render the message again when
	// the reveal finishes with the same options.
	activeChannelState(*v.m).timeline.rowCache.seed(message, opts, rows)
	return rows
}

// offscreenRows measures a timeline that is not on screen. It counts no
// rows, so settling into that timeline leaves its scroll offset alone, as
// applyMessage leaves a background channel's.
type offscreenRows struct{}

func (offscreenRows) RowCount() int { return 0 }
