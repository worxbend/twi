// Package eventstream is the bounded event stream the chat transports
// (twitch/irc, twitch/eventsub) hand to their consumer. Both adapters share
// one overflow policy through it: drop the oldest unread event.
package eventstream

import (
	"context"
	"sync/atomic"

	"github.com/worxbend/twi/internal/twitch"
)

// Sink buffers events for one consumer and never blocks the emitter.
//
// Emit runs on goroutines that must keep moving: the IRC parser goroutine
// also answers Twitch's PING, and the EventSub read loop must keep reading
// its socket. Blocking there costs the session, so when the consumer falls
// behind, Emit discards the oldest unread event to make room for the newest
// and counts it. Losing the oldest event is a far smaller failure than losing
// the connection, and the newest events (a fresh ban, the latest line) are
// the ones a live view needs.
//
// Every emitted event is either delivered to C or counted by Dropped, except
// events emitted after shutdown (the context ended or done closed), which are
// discarded uncounted.
type Sink struct {
	events  chan twitch.Event
	dropped atomic.Uint64
	done    <-chan struct{}
}

// New returns a Sink that holds up to buffer unread events. done, when not
// nil, ends emission once closed, like a cancelled Emit context.
func New(buffer int, done <-chan struct{}) *Sink {
	return &Sink{events: make(chan twitch.Event, buffer), done: done}
}

// Emit queues event without blocking. Several goroutines may emit at once.
// It must not be called after Close.
func (s *Sink) Emit(ctx context.Context, event twitch.Event) {
	if s.stopped(ctx) {
		return
	}
	select {
	case s.events <- event:
		return
	case <-ctx.Done():
		return
	case <-s.done:
		return
	default:
	}

	if s.stopped(ctx) {
		return
	}
	select {
	case <-s.events:
		s.dropped.Add(1)
	default:
	}
	// Another emitter may have taken the freed slot; then this event is the
	// one lost.
	select {
	case s.events <- event:
	case <-ctx.Done():
	case <-s.done:
	default:
		s.dropped.Add(1)
	}
}

func (s *Sink) stopped(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	case <-s.done:
		return true
	default:
		return false
	}
}

// C is the stream the consumer reads. It closes after Close.
func (s *Sink) C() <-chan twitch.Event { return s.events }

// Dropped is the number of events discarded because the buffer was full. It
// implements the count behind twitch.EventDropCounter.
func (s *Sink) Dropped() uint64 { return s.dropped.Load() }

// Close ends the stream. The owner calls it once, after every emitter has
// stopped.
func (s *Sink) Close() { close(s.events) }
