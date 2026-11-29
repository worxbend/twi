package app

import "github.com/worxbend/twi/internal/twitch"

// lookup returns the open channel named channel. Unlike ensure, it never
// creates one: only the user opening a channel, or a chat message or
// membership event arriving from the transport, may add a channel. Results of
// async work, such as a stream-status poll, a manual reconnect or a late
// transport state, resolve their channel here, so a channel the user closed
// while that work ran stays closed.
func (s *channelStateSet) lookup(channel string) (*channelState, bool) {
	if s == nil {
		return nil, false
	}
	state, ok := s.states[twitch.ChannelKey(channel)]
	return state, ok
}

// applyConnectionStateTo sets the status of the open channel that
// state.Channel names and returns it. A state for a channel that is not open
// is dropped and nil is returned.
func (s *channelStateSet) applyConnectionStateTo(state ConnectionState) *channelState {
	ch, ok := s.lookup(state.Channel)
	if !ok {
		return nil
	}
	state.Channel = ch.name
	ch.status = state
	return ch
}

// statusOf returns a channel's connection state without creating the channel.
// An empty name reads the active channel, or the empty state while nothing is
// open, as ensure does. A closed channel reads as the zero state.
func (s *channelStateSet) statusOf(channel string) ConnectionState {
	if twitch.NormalizeChannel(channel) == "" {
		return s.activeState().status
	}
	state, ok := s.lookup(channel)
	if !ok {
		return ConnectionState{}
	}
	return state.status
}
