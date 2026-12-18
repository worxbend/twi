package app

import (
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

// lookup returns the open channel named channel. Unlike ensure, it never
// creates one: channels open only through the user (the startup list, the
// channel picker, the /channels command). Results of async work, such as a
// stream-status poll, a manual reconnect or a late transport state, and events
// from the transport, such as a chat message or a membership event, resolve
// their channel here, so a channel the user closed meanwhile stays closed.
func (s *channelStateSet) lookup(channel string) (*channelState, bool) {
	if s == nil {
		return nil, false
	}
	state, ok := s.states[twitch.ChannelKey(channel)]
	return state, ok
}

// applyConnectionState sets the status of the channel state.Channel names,
// or of every open channel when it names none. The empty state takes an
// unnamed status while nothing is open.
func (s *channelStateSet) applyConnectionState(state livechat.ConnectionState) {
	if s == nil {
		return
	}
	if state.Channel != "" {
		s.applyConnectionStateTo(state)
		return
	}
	for _, key := range s.order {
		if ch := s.states[key]; ch != nil {
			ch.status = state
			ch.status.Channel = ch.name
		}
	}
	if s.empty() {
		s.emptyState().status = state
	}
}

// applyConnectionStateTo sets the status of the open channel that
// state.Channel names. A state for a channel that is not open is dropped.
func (s *channelStateSet) applyConnectionStateTo(state livechat.ConnectionState) {
	if ch, ok := s.lookup(state.Channel); ok {
		state.Channel = ch.name
		ch.status = state
	}
}

// statusOf returns a channel's connection state without creating the channel.
// An empty name reads the active channel, or the empty state while nothing is
// open, as ensure does. A closed channel reads as the zero state.
func (s *channelStateSet) statusOf(channel string) livechat.ConnectionState {
	if s == nil {
		return livechat.ConnectionState{}
	}
	if twitch.NormalizeChannel(channel) == "" {
		return s.activeState().status
	}
	state, ok := s.lookup(channel)
	if !ok {
		return livechat.ConnectionState{}
	}
	return state.status
}
