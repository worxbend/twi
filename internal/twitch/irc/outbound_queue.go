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
