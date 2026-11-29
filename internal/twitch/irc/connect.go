package irc

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

func (c *Client) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	emit := c.eventEmitter(ctx)
	if !c.emit.CompareAndSwap(nil, &emit) {
		return nil, errors.New("twitch IRC Connect called more than once")
	}

	lease, channelCount, err := c.reserveInitialLease(ctx)
	if err != nil {
		return nil, err
	}
	c.logger.Log(ctx, "twitch.irc.connect.start",
		slog.Int("channel_count", channelCount),
		slog.Int("buffer", cap(c.events.C())),
	)
	go c.startSession(ctx, lease, emit, c.currentClient())
	return c.events.C(), nil
}

// reserveInitialLease leases the configured channels for this account and
// installs the lease on the client. It reports how many channels it leased.
// A client closed while the lease was being taken gets no lease.
func (c *Client) reserveInitialLease(ctx context.Context) (*sendquota.ChannelLease, int, error) {
	c.mu.RLock()
	initialChannels := append([]string(nil), c.channels...)
	c.mu.RUnlock()
	lease, err := c.ports.reserveChannels(ctx, strings.ToLower(c.username), initialChannels)
	if err != nil {
		return nil, 0, err
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		_ = lease.Close()
		return nil, 0, gempir.ErrClientDisconnected
	default:
	}
	c.channelLease = lease
	c.mu.Unlock()
	if reclaimed := lease.ReclaimedCount(); reclaimed > 0 {
		c.logger.Log(ctx, "twitch.quota.stale_channel_leases_reclaimed", slog.Int("leases", reclaimed))
	}
	return lease, len(initialChannels), nil
}

// startSession owns one Connect: it runs the session until it ends, with
// maintenance beside it, then releases the lease and closes the event stream.
func (c *Client) startSession(ctx context.Context, lease *sendquota.ChannelLease, emit func(twitch.Event), client chatSession) {
	defer c.events.Close()
	defer lease.Close()
	stopMaintenance := c.startMaintenance(ctx, lease, emit)
	defer stopMaintenance()

	err := c.connectWithAuthRefresh(ctx, emit, client)
	if err == nil || errors.Is(err, gempir.ErrClientDisconnected) {
		c.logger.Log(ctx, "twitch.irc.connect.closed", slog.Bool("clean", true))
		emit(NormalizeDisconnect(nil, c.now()))
		return
	}
	safeErr := credentialSafeError(err)
	c.logger.Log(ctx, "twitch.irc.connect.failed", slog.String("error", safeErr.Error()))
	emit(NormalizeDisconnect(safeErr, c.now()))
}
