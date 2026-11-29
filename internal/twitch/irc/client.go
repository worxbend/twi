package irc

import (
	"context"
	"errors"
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
