package irc

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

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
	normalized := normalizeChannels(channels)
	if len(normalized) == 0 {
		return errMissingChannel
	}
	c.mu.RLock()
	fits := len(union(c.channels, normalized)) <= twitch.MaxJoinedChannels
	lease := c.channelLease
	c.mu.RUnlock()
	if !fits {
		return twitch.ErrTooManyChannels
	}
	if lease != nil {
		if err := lease.Add(ctx, normalized); err != nil {
			return err
		}
	}
	session, err := c.recordJoined(lease, normalized)
	if err != nil {
		return err
	}
	session.Join(normalized...)
	c.logger.Log(ctx, "twitch.irc.join", slog.Int("channel_count", len(normalized)))
	return nil
}

// recordJoined adds channels to the reconnect list and returns the session to
// join them on. It merges into the current list rather than a snapshot, so a
// Join or Depart that finished while the lease worked is kept, and checks the
// cap again against the merged list. On that refusal it hands the channels it
// leased but did not record back to the lease.
func (c *Client) recordJoined(lease *heldLease, channels []string) (chatSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	merged := union(c.channels, channels)
	if len(merged) <= twitch.MaxJoinedChannels {
		c.channels = merged
		return c.client, nil
	}
	if lease != nil {
		for _, channel := range channels {
			if !slices.Contains(c.channels, channel) {
				lease.queueRemove(channel)
			}
		}
	}
	return nil, twitch.ErrTooManyChannels
}

// Depart leaves a channel and drops it from the reconnect list. A PART the
// session refuses leaves the list unchanged, so the caller can retry. c.mu is
// held throughout so a reconnect cannot rebuild a session mid-departure.
func (c *Client) Depart(ctx context.Context, channel string) error {
	normalized := normalizeChannels([]string{channel})
	if len(normalized) == 0 {
		return errMissingChannel
	}
	target := normalized[0]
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
