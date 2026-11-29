package irc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventstream"
)

const (
	defaultEventBuffer = 128
)

// chatSession is one IRC connection. Its callbacks are fixed when the
// sessionFactory builds it.
type chatSession interface {
	ConnectContext(ctx context.Context) error
	Disconnect() error
	Join(channels ...string)
	Depart(channel string) error
	Say(channel, text string) error
	Reply(channel, parentMsgID, text string) error
}

// Client adapts parsed IRC messages into twi's normalized event stream.
type Client struct {
	channelLease       *sendquota.ChannelLease
	validateOAuth      func(context.Context) error
	validationInterval time.Duration
	ports              clientPorts
	roles              map[string]sendquota.Role
	client             chatSession
	username           string
	token              string
	channels           []string
	buffer             int
	now                func() time.Time
	recovery           authRecovery
	logger             debuglog.Logger
	mu                 sync.RWMutex

	done      chan struct{}
	closeOnce sync.Once

	// emit is the event sink Connect installs before any session callback can
	// run. Being set also guards Connect: a second call would spawn a second
	// read goroutine on the same session.
	emit atomic.Pointer[func(twitch.Event)]

	duplicates *duplicateGuard

	events *eventstream.Sink
	// connected tracks whether the IRC session has completed registration.
	// go-twitch-irc's Say/Reply queue a line and return nothing, so this is
	// the only way to tell a send that reached Twitch from one written into a
	// buffer on a dead socket.
	connected     atomic.Bool
	registrations atomic.Uint64
	lastEventAt   atomic.Int64
}

var (
	_ twitch.ChatClient       = (*Client)(nil)
	_ twitch.ChannelJoiner    = (*Client)(nil)
	_ twitch.EventDropCounter = (*Client)(nil)
)

// DroppedEvents implements EventDropCounter: the number of events discarded
// because the consumer could not keep up.
func (c *Client) DroppedEvents() uint64 {
	return c.events.Dropped()
}

// NewClient creates a Twitch IRC client without opening the network
// connection. Call Connect to start the read loop.
func NewClient(cfg Config) (*Client, error) {
	username := strings.TrimSpace(stripControlChars(cfg.Username))
	if username == "" {
		return nil, errors.New("missing Twitch username")
	}
	token := strings.TrimSpace(stripControlChars(cfg.OAuthToken))
	if token == "" {
		return nil, errors.New("missing Twitch OAuth token")
	}

	// Zero channels is a supported start: `twi chat` without
	// --channel/--channels connects to Twitch and waits for the /channels
	// picker to join the first one.
	channels := normalizeChannels(cfg.Channels)
	if len(channels) > twitch.MaxJoinedChannels {
		return nil, twitch.ErrTooManyChannels
	}

	buffer := cfg.Buffer
	if buffer <= 0 {
		buffer = defaultEventBuffer
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	secrets := append([]secret.Secret{secret.NewSecret(token)}, cfg.Secrets...)
	logger := cfg.DebugLogger.WithSecrets(secrets...)
	done := make(chan struct{})

	c := &Client{
		validateOAuth:      cfg.ValidateOAuth,
		validationInterval: cfg.ValidationInterval,
		ports:              portsFrom(cfg),
		roles:              make(map[string]sendquota.Role),
		username:           username,
		token:              token,
		channels:           channels,
		buffer:             buffer,
		now:                now,
		recovery: authRecovery{
			refresh:   cfg.RefreshOAuth,
			onRefresh: cfg.OnOAuthRefresh,
			secrets:   secrets,
		},
		logger:     logger,
		duplicates: newDuplicateGuard(now),
		done:       done,
		events:     eventstream.New(buffer, done),
	}
	c.client = c.newSession(token, channels)
	return c, nil
}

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

// eventEmitter returns the sink that session callbacks and the maintenance
// goroutines emit through for one Connect.
//
// emit drops the oldest queued event rather than blocking when the
// consumer falls behind (see eventstream.Sink). This function runs on
// go-twitch-irc's parser goroutine, which is also the goroutine that
// answers PING: blocking here stops keepalives and Twitch closes the
// connection.
func (c *Client) eventEmitter(ctx context.Context) func(twitch.Event) {
	return func(event twitch.Event) {
		if event.Kind != twitch.EventConnection {
			c.lastEventAt.Store(c.now().UnixNano())
		}
		// Track registration state on the way past: Send has no other way to
		// know whether the socket is live.
		if event.Kind == twitch.EventConnection {
			switch event.Connection.Type {
			case twitch.ConnectionEventConnect:
				c.resetRoles()
				c.connected.Store(true)
			case twitch.ConnectionEventReconnect, twitch.ConnectionEventDisconnect:
				// A reconnect means the registered session is gone: until the
				// replacement completes registration, Send must not report a
				// queue into a buffer that may never flush as success.
				c.connected.Store(false)
				c.resetRoles()
			}
		}
		c.events.Emit(ctx, event)
	}
}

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

func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.done)
		err = c.currentClient().Disconnect()
		if errors.Is(err, gempir.ErrConnectionIsNotOpen) {
			err = nil
		}
		c.mu.RLock()
		lease := c.channelLease
		c.mu.RUnlock()
		if lease != nil {
			leaseErr := lease.Close()
			if err == nil {
				err = leaseErr
			}
		}

	})
	return err
}

func (c *Client) currentClient() chatSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.client
}
