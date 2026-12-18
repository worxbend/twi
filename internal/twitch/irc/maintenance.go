package irc

import (
	"context"
	"errors"
	"log/slog"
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

// leaseRemoveTimeout bounds one own-PART lease release.
const leaseRemoveTimeout = 3 * time.Second

// heldLease is the channel lease of one Connect. Own-PART releases queue on
// removals for the maintenance goroutine, so the read loop never waits on the
// lease's file lock and fsync (NET-012).
type heldLease struct {
	leaseStore
	removals chan string
}

func newHeldLease(store leaseStore) *heldLease {
	return &heldLease{leaseStore: store, removals: make(chan string, twitch.MaxJoinedChannels)}
}

// queueRemove hands channel to the maintenance goroutine without waiting. It
// reports false when the queue is full: releases are stuck behind the lease.
func (l *heldLease) queueRemove(channel string) bool {
	select {
	case l.removals <- channel:
		return true
	default:
		return false
	}
}

// startMaintenance runs the goroutines that watch a session from the side:
// one applies queued lease releases and ends the client when the channel
// lease fails, the other validates the token periodically. stop cancels both
// and waits for them to return.
func (c *Client) startMaintenance(ctx context.Context, lease *heldLease, emit func(twitch.Event)) (stop func()) {
	maintenance, cancel := context.WithCancel(ctx)
	fail := func(err error) {
		emit(twitch.Event{Kind: twitch.EventError, Err: err})
		_ = c.stop()
	}
	var checking sync.WaitGroup
	checking.Go(func() { watchLease(maintenance, c.done, lease, fail) })
	if c.validation.check != nil {
		safe := func(err error) error { return credentialSafeError(err, c.recovery.snapshot(&c.mu)...) }
		checking.Go(func() {
			c.validation.run(maintenance, c.done, func(err error) { fail(safe(err)) }, func(err error) {
				c.logger.Log(maintenance, "twitch.irc.validate.transient_failure", slog.String("error", safe(err).Error()))
			})
		})
	}
	return func() { cancel(); checking.Wait() }
}

// watchLease applies queued releases and calls fail with the first error the
// lease reports or a release returns.
func watchLease(ctx context.Context, done <-chan struct{}, lease *heldLease, fail func(error)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case err := <-lease.Errors():
			fail(err)
			return
		case channel := <-lease.removals:
			if err := removeLeased(ctx, lease, channel); err != nil {
				if ctx.Err() != nil {
					return
				}
				fail(err)
				return
			}
		}
	}
}

// removeLeased releases one channel. A lease already closed has released
// every channel, so that is not an error.
func removeLeased(ctx context.Context, lease leaseStore, channel string) error {
	bounded, cancel := context.WithTimeout(ctx, leaseRemoveTimeout)
	defer cancel()
	err := lease.Remove(bounded, channel)
	if errors.Is(err, sendquota.ErrLeaseClosed) {
		return nil
	}
	return err
}

// run checks the token every interval. Only a rejection of the token
// (twitch.IsAuthError) ends the session: run calls fail with it and returns.
// Any other failure, such as a network error or a Twitch 5xx, is a transient
// outage that must not end chat (docs/auth.md): run hands it to transient
// and checks again at the next tick.
func (v tokenValidation) run(ctx context.Context, done <-chan struct{}, fail, transient func(error)) {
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
				select {
				case <-ctx.Done():
					return
				case <-done:
					return
				default:
				}
				if !twitch.IsAuthError(err) {
					transient(err)
					continue
				}
				fail(err)
				return
			}
		}
	}
}
