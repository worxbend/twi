package app

import (
	tea "charm.land/bubbletea/v2"
)

// Update is Bubble Tea's single entry point for everything that happens to
// the shell: a keypress, a mouse click, a resize, chat arriving, a timer
// firing, or a background request finishing.
//
// Each family of messages has its own handler below, and each handler reports
// whether it recognised the message. No two of them claim the same concrete
// message type, so the order they are tried in is only about readability -
// it cannot change which handler runs.
func (m shellModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if failure, ok := msg.(recorderErrorMsg); ok {
		m.recorderError = failure.err
		return m, nil
	}
	if model, cmd, handled := m.updateTerminalEvent(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.updateChatStream(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.updateTimers(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.updateAsyncResults(msg); handled {
		return model, cmd
	}
	return m, nil
}

// updateTimers handles the repeating ticks that move the shell forward on
// their own: the animation clock, the per-character message reveal, and the
// polls that refresh stream status and channel metrics. Each tick clears the
// "already scheduled" flag it was armed with and asks for the next one, so
// only ever one timer of each kind is in flight.
func (m *shellModel) updateTimers(msg tea.Msg) (shellModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case frameMsg:
		m.frames.frameTickScheduled = false
		m.advanceFrame(msg.At)
		cmd := m.scheduleFrameTick()
		return *m, cmd, true
	case streamStatusTickMsg:
		m.streamStatusTickScheduled = false
		cmd := tea.Batch(m.resolveStreamStatusCommand(), m.scheduleStreamStatusTick())
		return *m, cmd, true
	case channelMetricsTickMsg:
		m.metrics.channelMetricsTickScheduled = false
		cmd := tea.Batch(m.resolveChannelMetricsCommand(), m.scheduleChannelMetricsTick())
		return *m, cmd, true
	case systemNotificationFlushMsg:
		summary, ok := m.notifications.release(msg)
		if !ok {
			return *m, nil, true
		}
		return *m, systemNotificationCommand(m.lifetimeContext(), m.services.systemNotifier, m.debugLogger, summary), true
	case revealTickMsg:
		m.frames.revealTickScheduled = false
		// Every channel's queue advances, not just the active one: a reveal
		// still in flight when the user switches channel would otherwise
		// never complete or reschedule its tick.
		changed, completed := false, false
		for _, state := range m.revealQueueStates() {
			if state.timeline.revealQueue == nil || state.timeline.revealQueue.Len() == 0 {
				continue
			}
			result := state.timeline.revealQueue.Advance()
			m.completeReveals(state, result.Completed)
			changed = changed || result.Changed
			completed = completed || len(result.Completed) > 0
		}
		// A tick that revealed and completed nothing leaves the row count,
		// and so the scroll bounds, as they were (PERF-008).
		if changed || completed {
			m.clampScroll()
		}
		if m.hasPendingReveals() {
			cmd := m.scheduleRevealTick()
			return *m, cmd, true
		}
		if changed {
			model, cmd := m.withAsyncAssetCommands(nil)
			return model, cmd, true
		}
		return *m, nil, true
	}
	return *m, nil, false
}

// updateAsyncResults handles the answers to work the shell started earlier
// and did not wait for: a chat message finishing its trip to Twitch, a
// reconnect completing, and the API lookups behind stream status, channel
// metrics, emotes, clips, followed channels, and the stream-info and
// category editors, and preference saves.
func (m *shellModel) updateAsyncResults(msg tea.Msg) (shellModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case composerSendCompletedMsg:
		model, cmd := m.completeComposerSend(msg)
		return model, cmd, true
	case reconnectCompletedMsg:
		m.completeReconnect(msg)
		return *m, nil, true
	case streamStatusResolvedMsg:
		if msg.err != nil {
			// Only the first failure of a consecutive streak is logged: the
			// poll repeats every tick, so logging each one would flood the
			// debug log with the same error until Twitch answers again.
			if m.streamStatusErrorStreak == 0 {
				m.debugStreamStatusResolveFailed(msg.err)
			}
			m.streamStatusErrorStreak++
			return *m, nil, true
		}
		m.streamStatusErrorStreak = 0
		m.applyStreamStatusResults(msg.results)
		return *m, nil, true
	case channelMetricsResolvedMsg:
		return m.applyChannelMetrics(msg), nil, true
	case broadcasterIDResolvedMsg:
		m.applyBroadcasterIDResult(msg)
		model, cmd := m.withAsyncAssetCommands(nil)
		return model, cmd, true
	case emoteIndexResolvedMsg:
		m.applyEmoteIndexResult(msg)
		return *m, nil, true
	case followedChannelsResolvedMsg:
		m.applyFollowedChannels(msg)
		return *m, nil, true
	case streamInfoLoadedMsg:
		return m.applyStreamInfoLoaded(msg), nil, true
	case streamInfoSavedMsg:
		return m.applyStreamInfoSaved(msg), nil, true
	case categoryPickerDebounceMsg:
		model, cmd := m.applyCategoryPickerDebounce(msg)
		return model, cmd, true
	case categoryPickerResultsMsg:
		return m.applyCategoryPickerResults(msg), nil, true
	case streamMarkersLoadedMsg:
		return m.applyStreamMarkersLoaded(msg), nil, true
	case streamMarkerCreatedMsg:
		return m.applyStreamMarkerCreated(msg), nil, true
	case clipCreatedMsg:
		return m.applyClipCreated(msg), nil, true
	case preferencesSavedMsg:
		if feedback, failed := m.settings.saving.failureFeedback(msg); failed {
			m.activeChannelState().sending.feedback = feedback
		}
		return *m, nil, true
	}
	return *m, nil, false
}

// withAsyncAssetCommands schedules the async lookups that keep channel
// emote autocomplete current (broadcaster ID, then that channel's emote
// index) alongside whatever other commands the caller already produced.
func (m *shellModel) withAsyncAssetCommands(cmds ...tea.Cmd) (shellModel, tea.Cmd) {
	if cmd := m.scheduleBroadcasterIDLookup(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := m.scheduleEmoteIndexLookup(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return *m, batchNonNil(cmds...)
}

func batchNonNil(cmds ...tea.Cmd) tea.Cmd {
	nonNil := make([]tea.Cmd, 0, len(cmds))
	for _, cmd := range cmds {
		if cmd != nil {
			nonNil = append(nonNil, cmd)
		}
	}
	if len(nonNil) == 0 {
		return nil
	}
	return tea.Batch(nonNil...)
}
