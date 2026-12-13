package app

import "github.com/worxbend/twi/internal/app/timeline"

// noteMentionLogin classifies state against the signed-in login. A login
// change drops the retained row projection; the same login does not.
func noteMentionLogin(m *shellModel, state *channelState) {
	if state == nil {
		return
	}
	if state.timeline.syncMentionLogin(m.settings.identity.Login) {
		state.timeline.viewport.Invalidate()
	}
}

func toggleActiveMessageFilter(m *shellModel, filter timeline.MessageFilter) {
	state := activeChannelState(*m)
	state.messageFilters.Toggle(filter)
	state.timeline.viewport.Invalidate()
	m.after.refreshActiveChannel()
}

func resetActiveMessageFilters(m *shellModel) {
	state := activeChannelState(*m)
	if !state.messageFilters.Active() {
		return
	}
	state.messageFilters.Reset()
	state.timeline.viewport.Invalidate()
	m.after.refreshActiveChannel()
}
