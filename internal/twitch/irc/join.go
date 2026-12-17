package irc

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/twitch"
)

// Join subscribes to additional channels on the live connection. The channel
// list is also recorded so a reconnect rejoins everything currently open,
// not just the channels configured at startup.
//
// The lease takes a cross-process file lock and fsyncs, so c.mu stays
// released while it works: the read loop takes c.mu for every USERSTATE, and
// holding it here stalled chat delivery and PING handling (NET-012).
func (c *Client) Join(ctx context.Context, channels ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	normalized, err := validateWireChannels(channels)
	if err != nil {
		return err
	}
	if len(normalized) == 0 {
		return errMissingChannel
	}
	c.mu.RLock()
	closed := c.isClosed()
	fits := len(union(c.channels, normalized)) <= twitch.MaxJoinedChannels
	lease := c.channelLease
	c.mu.RUnlock()
	if closed {
		return gempir.ErrClientDisconnected
	}
	if !fits {
		return twitch.ErrTooManyChannels
	}
	for {
		if lease != nil {
			if err := lease.Add(ctx, normalized); err != nil {
				return err
			}
		}
		session, installedLease, err := c.recordJoined(lease, normalized)
		if err != nil {
			return err
		}
		if installedLease != nil {
			lease = installedLease
			continue
		}
		session.Join(normalized...)
		c.logger.Log(ctx, "twitch.irc.join", slog.Int("channel_count", len(normalized)))
		return nil
	}
}

// recordJoined adds channels to the reconnect list and returns the session to
// join them on. It merges into the current list rather than a snapshot, so a
// Join or Part that finished while the lease worked is kept, and checks the
// cap again against the merged list. On that refusal it hands the channels it
// leased but did not record back to the lease.
func (c *Client) recordJoined(lease *heldLease, channels []string) (chatSession, *heldLease, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.isClosed() {
		return nil, nil, gempir.ErrClientDisconnected
	}
	merged := union(c.channels, channels)
	if lease == nil && c.channelLease != nil {
		if len(merged) > twitch.MaxJoinedChannels {
			return nil, nil, twitch.ErrTooManyChannels
		}
		return nil, c.channelLease, nil
	}
	if len(merged) <= twitch.MaxJoinedChannels {
		c.channels = merged
		return c.client, nil, nil
	}
	if lease != nil {
		for _, channel := range channels {
			if !slices.Contains(c.channels, channel) {
				lease.queueRemove(channel)
			}
		}
	}
	return nil, nil, twitch.ErrTooManyChannels
}

// Part leaves a channel and drops it from the reconnect list. A PART the
// session refuses leaves the list unchanged, so the caller can retry. c.mu is
// held throughout so a reconnect cannot rebuild a session mid-departure.
func (c *Client) Part(ctx context.Context, channel string) error {
	target, err := validateWireChannel(channel)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if err := c.client.Part(target); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("leave #%s: %w", target, err)
	}
	c.channels = slices.DeleteFunc(slices.Clone(c.channels), func(existing string) bool { return existing == target })
	c.roles.forget(target)
	c.mu.Unlock()
	c.logger.Log(ctx, "twitch.irc.depart", slog.String("channel", target))
	return nil
}
