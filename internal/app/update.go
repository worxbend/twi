package app

import (
	tea "charm.land/bubbletea/v2"
)

// Update is Bubble Tea's single entry point for everything that happens to
// the shell: a keypress, a mouse click, a resize, chat arriving, a timer
// firing, or a background request finishing.
//
// Bubble Tea hands the model over by value, so Update works on its own copy:
// route mutates that copy in place, the follow-up work the handler asked for
// runs once, and the copy is returned as the next model.
func (m shellModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.route(msg)
	after := m.after
	m.after = afterRoute{}
	if after.clampScroll {
		m.clampScroll()
	}
	if after.assetLookups {
		cmd = tea.Batch(cmd, m.scheduleBroadcasterIDLookup(), m.scheduleEmoteIndexLookup())
	}
	return m, cmd
}

// afterRoute is the follow-up work a handler asks Update to run once, after
// the message is handled, instead of each handler running it inline. It is
// zero between messages.
type afterRoute struct {
	// clampScroll re-clamps the active channel's scroll offset, because the
	// chat rows, the layout, or the active channel changed.
	clampScroll bool
	// assetLookups schedules the lookups that keep the active channel's emote
	// autocomplete current: its broadcaster ID, then its emote index.
	assetLookups bool
}

// refreshActiveChannel asks for both follow-ups, for a change that may leave
// the active channel's rows out of bounds and its emotes not yet looked up:
// a channel switch, a message-filter change, a resize, or a new chat message.
func (a *afterRoute) refreshActiveChannel() {
	a.clampScroll = true
	a.assetLookups = true
}

// route hands msg to the handler that owns its type: what the terminal
// reports, chat arriving from the connected source, and the shell's own
// timers. The answers to background work go on to routeAsyncResult. No two
// arms claim the same concrete type, so their order is only for reading.
//
// The membership, user-state, and moderation streams each read one value
// off a channel; ok is false once that channel closed, and then nothing is
// re-armed. A closed membership stream is not a chat failure: Twitch simply
// stops sending membership for busy channels, so the roster stays on its
// message-recency fallback.
func (m *shellModel) route(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case recorderErrorMsg:
		m.recorderError = msg.err
	case tea.PasteMsg:
		*m, cmd = m.handlePaste(msg.Content)
	case tea.KeyPressMsg:
		*m, cmd = m.handleKey(msg)
	case tea.MouseMsg:
		cmd = m.onMouse(msg)
	case tea.WindowSizeMsg:
		m.onWindowSize(msg)
	case tea.FocusMsg:
		m.terminalFocused = true
	case tea.BlurMsg:
		m.terminalFocused = false
	case chatClientMessageMsg:
		cmd = m.onChatMessage(msg)
	case chatClientConnectionStateMsg:
		cmd = m.onConnectionState(msg)
	case chatClientMembershipMsg:
		if msg.ok {
			m.applyMembershipEvent(msg.membership)
			cmd = m.nextClientMembershipCommand()
		}
	case chatClientUserStateMsg:
		if msg.ok {
			m.applyUserState(msg.state)
			cmd = m.nextClientUserStateCommand()
		}
	case chatClientModerationMsg:
		if msg.ok {
			m.applyModeration(msg.event)
			cmd = m.nextClientModerationCommand()
		}
	case frameMsg:
		cmd = m.onFrame(msg)
	case streamStatusTickMsg:
		m.streamStatus.tickScheduled = false
		cmd = tea.Batch(m.resolveStreamStatusCommand(), m.scheduleStreamStatusTick())
	case channelMetricsTickMsg:
		m.metrics.channelMetricsTickScheduled = false
		cmd = tea.Batch(m.resolveChannelMetricsCommand(), m.scheduleChannelMetricsTick())
	case systemNotificationFlushMsg:
		if summary, ok := m.notifications.release(msg); ok {
			cmd = systemNotificationCommand(m.lifetimeContext(), m.services.systemNotifier, m.debugLogger, summary)
		}
	case revealTickMsg:
		cmd = m.onRevealTick()
	default:
		cmd = m.routeAsyncResult(msg)
	}
	return cmd
}

// onWindowSize records the terminal's new size. Reveals in flight were
// wrapped at the old width, so their rows are rendered again.
func (m *shellModel) onWindowSize(msg tea.WindowSizeMsg) {
	m.width = msg.Width
	m.height = msg.Height
	m.refreshActiveRevealRows()
	m.after.refreshActiveChannel()
}

// routeAsyncResult hands over the answers to work the shell started earlier
// and did not wait for: a chat message finishing its trip to Twitch, a
// reconnect completing, the API lookups behind stream status, channel
// metrics, emotes, clips, followed channels, the stream-info and category
// editors, and preference saves. Anything else is not the shell's message.
func (m *shellModel) routeAsyncResult(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case composerSendCompletedMsg:
		cmd = m.onComposerSendCompleted(msg)
	case reconnectCompletedMsg:
		m.onReconnectCompleted(msg)
	case streamStatusResolvedMsg:
		m.onStreamStatusResolved(msg)
	case channelMetricsResolvedMsg:
		m.onChannelMetricsResolved(msg)
	case broadcasterIDResolvedMsg:
		m.applyBroadcasterIDResult(msg)
		m.after.assetLookups = true
	case emoteIndexResolvedMsg:
		m.applyEmoteIndexResult(msg)
	case followedChannelsResolvedMsg:
		m.applyFollowedChannels(msg)
	case streamInfoLoadedMsg:
		m.onStreamInfoLoaded(msg)
	case streamInfoSavedMsg:
		m.onStreamInfoSaved(msg)
	case categoryPickerDebounceMsg:
		cmd = m.onCategoryPickerDebounce(msg)
	case categoryPickerResultsMsg:
		m.onCategoryPickerResults(msg)
	case streamMarkersLoadedMsg:
		m.onStreamMarkersLoaded(msg)
	case streamMarkerCreatedMsg:
		m.onStreamMarkerCreated(msg)
	case clipCreatedMsg:
		m.onClipCreated(msg)
	case preferencesSavedMsg:
		if feedback, failed := m.settings.saving.failureFeedback(msg); failed {
			m.settings.notice = statusNotice{kind: noticeError, text: feedback, at: m.frames.lastFrameAt}
		}
	}
	return cmd
}
