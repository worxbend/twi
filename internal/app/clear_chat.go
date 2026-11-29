package app

func clearLocalChat(m *shellModel) {
	state := activeChannelState(*m)
	state.timeline.clearLocal(m.channels.animationConfig, m.channels.clock)
}
