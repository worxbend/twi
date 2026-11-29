package app

func (m *shellModel) clearLocalChat() {
	state := m.activeChannelState()
	state.timeline.clearLocal(m.channels.animationConfig, m.channels.clock)
}
