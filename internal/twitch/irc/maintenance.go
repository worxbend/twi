package irc

import (
	"context"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// tokenValidation is the caller's bounded token check, run every interval
// while a session is up. A nil check disables it; an interval of zero or
// less means hourly.
type tokenValidation struct {
	check    func(context.Context) error
	interval time.Duration
}

// startMaintenance runs the goroutines that watch a session from the side:
// one ends the client when the channel lease fails, the other validates the
// token periodically. stop cancels both and waits for them to return.
func (c *Client) startMaintenance(ctx context.Context, lease *sendquota.ChannelLease, emit func(twitch.Event)) (stop func()) {
	maintenance, cancel := context.WithCancel(ctx)
	fail := func(err error) {
		emit(twitch.Event{Kind: twitch.EventError, Err: err})
		_ = c.Close()
	}
	var checking sync.WaitGroup
	checking.Go(func() { watchLease(maintenance, c.done, lease, fail) })
	if c.validation.check != nil {
		checking.Go(func() { c.validation.run(maintenance, c.done, fail) })
	}
	return func() { cancel(); checking.Wait() }
}

// watchLease calls fail with the first error the channel lease reports.
func watchLease(ctx context.Context, done <-chan struct{}, lease *sendquota.ChannelLease, fail func(error)) {
	select {
	case <-ctx.Done():
		return
	case <-done:
		return
	case err := <-lease.Errors():
		fail(err)
	}
}

// run checks the token every interval and calls fail with the first error,
// made credential-safe.
func (v tokenValidation) run(ctx context.Context, done <-chan struct{}, fail func(error)) {
	interval := v.interval
	if interval <= 0 {
		interval = time.Hour
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			bounded, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := v.check(bounded)
			cancel()
			if err != nil {
				fail(credentialSafeError(err))
				return
			}
		}
	}
}
