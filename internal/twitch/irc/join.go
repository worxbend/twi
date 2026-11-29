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
func (c *Client) Join(ctx context.Context, channels ...string) error {
	normalized := normalizeChannels(channels)
	if len(normalized) == 0 {
		return errMissingChannel
	}
	c.mu.Lock()
	pending := append([]string(nil), c.channels...)
	for _, channel := range normalized {
		if !slices.Contains(pending, channel) {
			pending = append(pending, channel)
		}
	}
	if len(pending) > twitch.MaxJoinedChannels {
		c.mu.Unlock()
		return twitch.ErrTooManyChannels
	}
	if c.channelLease != nil {
		if err := c.channelLease.Add(ctx, normalized); err != nil {
			c.mu.Unlock()
			return err
		}
	}
	c.channels = pending
	c.mu.Unlock()
	c.currentClient().Join(normalized...)
	c.logger.Log(ctx, "twitch.irc.join", slog.Int("channel_count", len(normalized)))
	return nil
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
	if err := c.client.Depart(target); err != nil {
		c.mu.Unlock()
		return fmt.Errorf("leave #%s: %w", target, err)
	}
	c.channels = slices.DeleteFunc(slices.Clone(c.channels), func(existing string) bool { return existing == target })
	delete(c.roles, target)
	c.mu.Unlock()
	c.logger.Log(ctx, "twitch.irc.depart", slog.String("channel", target))
	return nil
}
