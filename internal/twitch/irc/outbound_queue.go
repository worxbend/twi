package irc

import "github.com/worxbend/twi/internal/twitch"

// offer queues a user's chat line without blocking. A full queue refuses this
// one line and leaves the session up: closing the session here would drop
// every joined channel because of one burst (NET-003). Keepalives and JOINs
// keep the fail-fast managedSession.enqueue, because losing one of those
// breaks the session anyway.
func offer(queue chan<- string, line string) error {
	select {
	case queue <- line:
		return nil
	default:
		return twitch.ErrSendQueueFull
	}
}

// offerRegistered offers a chat line only while s is registered and running.
// Client.Send checks its connected flag first, but the session can end after
// that check; testing here, under s.mu with the queueing, refuses a line that
// no writer would send instead of reporting it queued (T-187). An ended
// session has registered cleared (endRegistration), terminal set (fail) or
// closed set (Disconnect).
//
// offerRegistered and endRegistration are package funcs, not methods, only
// because managedSession is at its method budget until the irc split.
func offerRegistered(s *managedSession, line string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.registered || s.terminal != nil || s.closed {
		return twitch.ErrNotConnected
	}
	return offer(s.outgoing, line)
}

// endRegistration runs when ConnectContext's read loop returns: the session
// will never write again, so it no longer counts as registered.
func endRegistration(s *managedSession) {
	s.mu.Lock()
	s.registered = false
	s.mu.Unlock()
}

// offerChannelMessage validates channel before framing and queueing a PRIVMSG.
func offerChannelMessage(s *managedSession, channel, prefix, text string) error {
	valid, err := validateWireChannel(channel)
	if err != nil {
		return err
	}
	return offerRegistered(s, prefix+"PRIVMSG #"+valid+" :"+truncateChatMessage(text))
}
