package irc

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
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

	c.mu.RLock()
	initialChannels := append([]string(nil), c.channels...)
	c.mu.RUnlock()
	lease, err := c.ports.reserveChannels(ctx, strings.ToLower(c.username), initialChannels)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		_ = lease.Close()
		return nil, gempir.ErrClientDisconnected
	default:
	}
	c.channelLease = lease
	c.mu.Unlock()
	if reclaimed := lease.ReclaimedCount(); reclaimed > 0 {
		c.logger.Log(ctx, "twitch.quota.stale_channel_leases_reclaimed", slog.Int("leases", reclaimed))
	}
	channelCount := len(initialChannels)
	c.logger.Log(ctx, "twitch.irc.connect.start",
		slog.Int("channel_count", channelCount),
		slog.Int("buffer", c.buffer),
	)
	client := c.currentClient()

	go func() {
		defer c.events.Close()
		defer lease.Close()
		maintenance, cancelMaintenance := context.WithCancel(ctx)
		var checking sync.WaitGroup
		defer func() { cancelMaintenance(); checking.Wait() }()
		checking.Add(1)
		go func() {
			defer checking.Done()
			select {
			case <-maintenance.Done():
				return
			case <-c.done:
				return
			case err := <-lease.Errors():
				emit(twitch.Event{Kind: twitch.EventError, Err: err})
				_ = c.Close()
			}
		}()
		if c.validateOAuth != nil {
			checking.Add(1)
			go func() {
				defer checking.Done()
				interval := c.validationInterval
				if interval <= 0 {
					interval = time.Hour
				}
				ticker := time.NewTicker(interval)
				defer ticker.Stop()
				for {
					select {
					case <-maintenance.Done():
						return
					case <-c.done:
						return
					case <-ticker.C:
						bounded, cancel := context.WithTimeout(maintenance, 15*time.Second)
						err := c.validateOAuth(bounded)
						cancel()
						if err != nil {
							emit(twitch.Event{Kind: twitch.EventError, Err: credentialSafeError(err)})
							_ = c.Close()
							return
						}
					}
				}
			}()
		}

		err := c.connectWithAuthRefresh(ctx, emit, client)
		if err == nil || errors.Is(err, gempir.ErrClientDisconnected) {
			c.logger.Log(ctx, "twitch.irc.connect.closed", slog.Bool("clean", true))
			emit(NormalizeDisconnect(nil, c.now()))
			return
		}
		safeErr := credentialSafeError(err)
		c.logger.Log(ctx, "twitch.irc.connect.failed", slog.String("error", safeErr.Error()))
		emit(NormalizeDisconnect(safeErr, c.now()))
	}()

	return c.events.C(), nil
}
