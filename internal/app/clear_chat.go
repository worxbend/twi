package app

import (
	"github.com/worxbend/twi/internal/animation"
	"github.com/worxbend/twi/internal/twitch"
)

func (m *shellModel) clearLocalChat() {
	state := m.activeChannelState()
	state.clearLocal(m.channels.animationConfig, m.channels.clock)
}

// clearLocal drops the channel's retained backlog, its pending reveals and
// its local echoes. It changes only this client's view: nothing is sent to
// Twitch.
func (s *channelState) clearLocal(cfg animation.Config, clock animation.Clock) {
	s.messages = nil
	s.scrollOffset = 0
	s.activeOrder = nil
	s.activeMessages = make(map[string]twitch.ChatMessage)
	s.localEchoes = make(map[string]struct{})
	s.revealQueue = animation.NewQueue(cfg, clock)
}
