package irc

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/worxbend/twi/internal/secret"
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
	Part(channel string) error
	Say(channel, text string) error
	Reply(channel, parentMsgID, text string) error
}

// accountSession is the IRC login Client.mu guards: the live session, the
// access token it authenticated with, the channels a reconnect rejoins, and
// the lease of those channels. Copy a field out before lease IO. Holding
// Client.mu across that IO stalls USERSTATE and PING on the read loop.
type accountSession struct {
	client       chatSession
	token        string
	channels     []string
	channelLease *heldLease
}

// clientLifecycle holds the shutdown state of one Client.
// cancel and sessionDone are guarded by Client.mu; done is closed once under
// closeOnce.
type clientLifecycle struct {
	done        chan struct{}
	closeOnce   sync.Once
	cancel      context.CancelFunc
	connectDone chan struct{}
	sessionDone chan struct{}
	leaseErr    error
	stopErr     error
}

func (l *clientLifecycle) isClosed() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// Client adapts parsed IRC messages into twi's normalized event stream.
type Client struct {
	accountSession
	validation tokenValidation
	ports      clientPorts
	roles      roleTracker
	username   string
	now        func() time.Time
	recovery   authRecovery
	logger     DebugLogger
	mu         sync.RWMutex

	clientLifecycle

	// emit is the event sink Connect installs before any session callback can
	// run. Being set also guards Connect: a second call would spawn a second
	// read goroutine on the same session.
	emit atomic.Pointer[func(twitch.Event)]

	duplicates *duplicateGuard

	events *eventstream.Sink
	connectionState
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
	username, err := validateWireUsername(cfg.Username)
	if err != nil {
		return nil, err
	}
	token, err := validateWireToken(cfg.OAuthToken)
	if err != nil {
		return nil, err
	}

	// Zero channels is a supported start: `twi chat` without
	// --channel/--channels connects to Twitch and waits for the /channels
	// picker to join the first one.
	channels, err := validateWireChannels(cfg.Channels)
	if err != nil {
		return nil, err
	}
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
	logger := cfg.DebugLogger
	if logger == nil {
		logger = noDebugLog{}
	}
	logger.AddSecrets(secrets...)
	done := make(chan struct{})

	c := &Client{
		token:      token,
		channels:   channels,
		validation: tokenValidation{check: cfg.ValidateOAuth, interval: cfg.ValidationInterval},
		ports:      portsFrom(cfg),
		username:   username,
		now:        now,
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

// stop triggers shutdown without waiting for startSession to return. Callers
// running inside startSession or its maintenance goroutines must call stop
// rather than Close to avoid self-deadlock.
func (c *Client) stop() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		close(c.done)
		cancel := c.cancel
		client := c.client
		c.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if client != nil {
			// A session whose socket already closed, because the server
			// dropped it or cancellation closed it first, has nothing left
			// to close.
			err := client.Disconnect()
			if !errors.Is(err, net.ErrClosed) {
				c.stopErr = err
			}
		}
	})
	return c.stopErr
}

func recordLeaseErr(c *Client, err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	if c.leaseErr == nil {
		c.leaseErr = err
	}
	c.mu.Unlock()
}

func (c *Client) Close() error {
	err := c.stop()
	c.mu.Lock()
	connectDone := c.connectDone
	sessionDone := c.sessionDone
	c.mu.Unlock()
	if connectDone != nil && sessionDone == nil {
		<-connectDone
		c.mu.Lock()
		sessionDone = c.sessionDone
		c.mu.Unlock()
	}
	if sessionDone != nil {
		<-sessionDone
	}
	c.mu.Lock()
	var lease *heldLease
	if sessionDone == nil {
		lease = c.channelLease
		c.channelLease = nil
	}
	c.mu.Unlock()
	if lease != nil {
		recordLeaseErr(c, lease.Close())
	}
	c.mu.Lock()
	leaseErr := c.leaseErr
	c.mu.Unlock()
	return errors.Join(err, leaseErr)
}

func (c *Client) currentClient() chatSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.client
}
