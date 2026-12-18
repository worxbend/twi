package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
)

// Update is Bubble Tea's single entry point for everything that happens to
// the shell: a keypress, a mouse click, a resize, chat arriving, a timer
// firing, or a background request finishing.
//
// Bubble Tea hands the model over by value, so Update works on its own copy:
// route mutates that copy in place, the follow-up work the handler asked for
// runs once, and the copy is returned as the next model.
func (m shellModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	stampUpdate(&m)
	cmd := route(&m, msg)
	after := m.after
	m.after = afterRoute{}
	if after.clampScroll {
		clampScroll(&m)
	}
	if after.assetLookups {
		cmd = tea.Batch(cmd, scheduleBroadcasterIDLookup(&m), scheduleEmoteIndexLookup(&m))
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
func route(m *shellModel, msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case recorderErrorMsg:
		m.recorderError = msg.err
	case tea.PasteMsg:
		cmd = handlePaste(m, msg.Content)
	case tea.KeyPressMsg:
		cmd = handleKey(m, msg)
	case tea.MouseMsg:
		cmd = onMouse(m, msg)
	case tea.WindowSizeMsg:
		onWindowSize(m, msg)
	case tea.FocusMsg:
		m.terminalFocused = true
	case tea.BlurMsg:
		m.terminalFocused = false
	case chatClientMessageMsg:
		cmd = onChatMessage(m, msg)
	case chatClientMessageBatchMsg:
		cmd = onChatMessageBatch(m, msg)
	case chatClientConnectionStateMsg:
		cmd = onConnectionState(m, msg)
	case chatClientMembershipMsg:
		if msg.ok {
			applyMembershipEvent(m, msg.membership)
			cmd = nextClientMembershipCommand(*m)
		}
	case chatClientUserStateMsg:
		if msg.ok {
			applyUserState(m, msg.state)
			cmd = nextClientUserStateCommand(*m)
		}
	case chatClientModerationMsg:
		if msg.ok {
			applyModeration(m, msg.event)
			cmd = nextClientModerationCommand(*m)
		}
	case frameMsg:
		cmd = onFrame(m, msg)
	case streamStatusTickMsg:
		tickState(m).streamStatus = false
		cmd = tea.Batch(resolveStreamStatusCommand(*m), scheduleStreamStatusTick(m))
	case channelMetricsTickMsg:
		tickState(m).channelMetrics = false
		cmd = tea.Batch(resolveChannelMetricsCommand(*m), scheduleChannelMetricsTick(m))
	case widget.SystemNotificationFlushMsg:
		if summary, ok := m.notifications.Release(msg); ok {
			env := m.shellEnv
			cmd = systemNotificationCommand(env.lifetime, env.services.systemNotifier, env.debugLogger, summary)
		}
	case revealTickMsg:
		cmd = onRevealTick(m)
	default:
		cmd = routeAsyncResult(m, msg)
	}
	return cmd
}

// onWindowSize records the terminal's new size. Reveals in flight were
// wrapped at the old width, so their rows are rendered again.
func onWindowSize(m *shellModel, msg tea.WindowSizeMsg) {
	m.width = msg.Width
	m.height = msg.Height
	refreshRevealRows(m, activeChannelState(*m), false)
	invalidateChatViewports(m)
	m.after.refreshActiveChannel()
}

// routeAsyncResult hands over the answers to work the shell started earlier
// and did not wait for: a chat message finishing its trip to Twitch, a
// reconnect completing, a refused join or part, the API lookups behind
// stream status, channel metrics, emotes, clips, followed channels, the
// stream-info and category editors, and preference saves. Anything else is
// not the shell's message.
func routeAsyncResult(m *shellModel, msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case composerSendCompletedMsg:
		cmd = onComposerSendCompleted(m, msg)
	case reconnectCompletedMsg:
		onReconnectCompleted(m, msg)
	case channelTransportOpFailedMsg:
		onChannelTransportOpFailed(m, msg)
	case streamStatusResolvedMsg:
		onStreamStatusResolved(m, msg)
	case channelMetricsResolvedMsg:
		onChannelMetricsResolved(m, msg)
	case broadcasterIDResolvedMsg:
		applyBroadcasterIDResult(m, msg)
		m.after.assetLookups = true
	case emoteIndexResolvedMsg:
		applyEmoteIndexResult(m, msg)
	case followedChannelsResolvedMsg:
		applyFollowedChannels(m, msg)
	case streamInfoLoadedMsg:
		onStreamInfoLoaded(m, msg)
	case streamInfoSavedMsg:
		onStreamInfoSaved(m, msg)
	case categoryPickerDebounceMsg:
		cmd = onCategoryPickerDebounce(m, msg)
	case categoryPickerResultsMsg:
		onCategoryPickerResults(m, msg)
	case streamMarkersLoadedMsg:
		onStreamMarkersLoaded(m, msg)
	case streamMarkerCreatedMsg:
		onStreamMarkerCreated(m, msg)
	case clipCreatedMsg:
		onClipCreated(m, msg)
	case widget.PreferencesSavedMsg:
		if feedback, failed := m.settings.saving.FailureFeedback(msg); failed {
			m.settings.notice = widget.StatusNotice{Kind: widget.NoticeError, Text: feedback, At: m.frames.lastFrameAt}
		}
	}
	return cmd
}
