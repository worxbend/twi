package app

import (
	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/twitch"
)

func (m *shellModel) clearLocalChat() {
	state := m.activeChannelState()
	state.messages = nil
	state.scrollOffset = 0
	state.activeOrder = nil
	state.activeMessages = make(map[string]twitch.ChatMessage)
	state.localEchoes = make(map[string]struct{})
	if m.channels != nil {
		state.revealQueue = animation.NewQueue(m.channels.animationConfig, m.channels.clock)
	}
}
