package irc

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/twitch"
)

func (c *Client) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	emit := c.eventEmitter(runCtx)
	if !c.emit.CompareAndSwap(nil, &emit) {
		cancel()
		return nil, errors.New("twitch IRC Connect called more than once")
	}
	c.mu.Lock()
	if c.isClosed() {
		c.mu.Unlock()
		cancel()
		return nil, gempir.ErrClientDisconnected
	}
	connectDone := make(chan struct{})
	c.cancel = cancel
	c.connectDone = connectDone
	c.mu.Unlock()
	defer close(connectDone)

	lease, leased, err := c.reserveInitialLease(runCtx)
	if err != nil {
		cancel()
		return nil, err
	}
	client, channelCount, err := installInitialLease(runCtx, c, lease, leased)
	if err != nil {
		cancel()
		return nil, err
	}

	if reclaimed := lease.ReclaimedCount(); reclaimed > 0 {
		c.logger.Log(runCtx, "twitch.quota.stale_channel_leases_reclaimed", slog.Int("leases", reclaimed))
	}
	c.logger.Log(runCtx, "twitch.irc.connect.start",
		slog.Int("channel_count", channelCount),
		slog.Int("buffer", cap(c.events.C())),
	)
	go c.startSession(runCtx, lease, emit, client)
	return c.events.C(), nil
}

// reserveInitialLease leases the configured channels for this account and
// reports which channels it leased.
func (c *Client) reserveInitialLease(ctx context.Context) (*heldLease, []string, error) {
	c.mu.RLock()
	initialChannels := append([]string(nil), c.channels...)
	c.mu.RUnlock()
	store, err := c.ports.reserveChannels(ctx, strings.ToLower(c.username), initialChannels)
	if err != nil {
		return nil, nil, err
	}
	return newHeldLease(store), initialChannels, nil
}

// installInitialLease extends lease with any channels joined while
// reserveInitialLease was in flight, then publishes the lease under c.mu.
func installInitialLease(ctx context.Context, c *Client, lease *heldLease, leased []string) (chatSession, int, error) {
	for {
		c.mu.Lock()
		if c.isClosed() {
			c.mu.Unlock()
			recordLeaseErr(c, lease.Close())
			return nil, 0, gempir.ErrClientDisconnected
		}
		extra := unleasedChannels(c.channels, leased)
		if len(extra) == 0 {
			c.channelLease = lease
			c.sessionDone = make(chan struct{})
			client := c.client
			count := len(c.channels)
			c.mu.Unlock()
			return client, count, nil
		}
		c.mu.Unlock()
		if err := lease.Add(ctx, extra); err != nil {
			recordLeaseErr(c, lease.Close())
			return nil, 0, err
		}
		leased = union(leased, extra)
	}
}

func unleasedChannels(current, leased []string) []string {
	var extra []string
	for _, channel := range current {
		if !slices.Contains(leased, channel) {
			extra = append(extra, channel)
		}
	}
	return extra
}

// startSession owns one Connect: it runs the session until it ends, with
// maintenance beside it, then releases the lease and closes the event stream.
func (c *Client) startSession(ctx context.Context, lease *heldLease, emit func(twitch.Event), client chatSession) {
	c.mu.RLock()
	cancel := c.cancel
	sessionDone := c.sessionDone
	c.mu.RUnlock()
	defer close(sessionDone)
	defer cancel()
	defer c.events.Close()
	defer func() { recordLeaseErr(c, lease.Close()) }()
	stopMaintenance := c.startMaintenance(ctx, lease, emit)
	defer stopMaintenance()

	err := c.connectWithAuthRefresh(ctx, emit, client)
	if err == nil || errors.Is(err, gempir.ErrClientDisconnected) || c.isClosed() {
		c.logger.Log(ctx, "twitch.irc.connect.closed", slog.Bool("clean", true))
		emit(NormalizeDisconnect(nil, c.now()))
		return
	}
	safeErr := credentialSafeError(err, c.recovery.snapshot(&c.mu)...)
	c.logger.Log(ctx, "twitch.irc.connect.failed", slog.String("error", safeErr.Error()))
	emit(NormalizeDisconnect(safeErr, c.now()))
}
