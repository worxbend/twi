package livechat

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// moderationDeliveryTimeout bounds how long a full moderation stream may hold
// the event goroutine, which also feeds durable capture (SHELL-007).
const moderationDeliveryTimeout = 250 * time.Millisecond

// offer sends v without blocking and reports whether ch took it.
func offer[T any](ch chan<- T, v T) bool {
	select {
	case ch <- v:
		return true
	default:
		return false
	}
}

// moderationOutbox delivers moderation events to the UI.
//
// Policy: a moderation event hides text the UI already shows, so a full stream
// gets a bounded wait instead of the immediate drop the other streams use. The
// wait is bounded because the same goroutine records every event before it
// reaches the UI: a stalled UI must not stall durable capture. After one
// timeout the outbox stops waiting until the UI takes an event again, so a
// burst costs one timeout in total, not one per event. A dropped event is
// still in history; the caller counts it into DroppedMessages.
//
// Only the source's event goroutine calls deliver, so stalled needs no lock.
type moderationOutbox struct {
	events  chan twitch.ModerationEvent
	stalled bool
}

// deliver reports whether event was dropped. Cancellation is shutdown, not a
// drop.
func (o *moderationOutbox) deliver(ctx context.Context, event twitch.ModerationEvent) (dropped bool) {
	if offer(o.events, event) {
		o.stalled = false
		return false
	}
	if o.stalled {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(moderationDeliveryTimeout)
	defer timer.Stop()
	select {
	case o.events <- event:
		return false
	case <-ctx.Done():
		return false
	case <-timer.C:
		o.stalled = true
		return true
	}
}
