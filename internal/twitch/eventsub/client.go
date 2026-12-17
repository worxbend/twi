// Package eventsub adapts Twitch EventSub WebSocket chat notifications.
package eventsub

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventstream"
)

const (
	defaultBuffer         = 128
	defaultConnectTimeout = 30 * time.Second
)

// Client reads chat for its configured channels over one EventSub WebSocket
// session, following Twitch's session reconnects. It is single-use: Connect
// once, then Close, which the caller owns. Its methods are safe for
// concurrent use.
type Client struct {
	sockets          map[*websocket.Conn]struct{}
	closed           bool
	config           Config
	cancel           context.CancelFunc
	connectDone      chan struct{}
	done             chan struct{}
	mu               sync.Mutex
	started          bool
	terminal         error
	lease            *sendquota.ChannelLease
	releaseLeaseOnce sync.Once
	leaseErr         error
	events           *eventstream.Sink
	malformed        atomic.Uint64
	// acquirePermit takes the account's IRC join permit before a chat message
	// subscription; tests replace Quota.AcquireConnection.
	acquirePermit func(ctx context.Context, account string, kind sendquota.ConnectionKind, count int) error
}

// NewClient validates config, copies its slices and fills its defaults. It
// opens no connection.
func NewClient(config Config) (*Client, error) {
	if config.AccountLogin == "" || config.UserID == "" || config.Subscriber == nil || len(config.Channels) == 0 || len(config.Channels) > twitch.MaxEventSubReadChannels {
		return nil, errors.New("EventSub requires account, user, subscriber and 1 to 42 channels")
	}
	for _, channel := range config.Channels {
		if channel.Login == "" || channel.ID == "" {
			return nil, errors.New("EventSub channels require resolved identity")
		}
	}
	if config.URL == "" {
		config.URL = "wss://eventsub.wss.twitch.tv/ws"
	}
	httpClient := &http.Client{Timeout: 15 * time.Second}
	if config.HTTPClient != nil {
		copied := *config.HTTPClient
		httpClient = &copied
	}
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	config.HTTPClient = httpClient
	if config.Buffer <= 0 {
		config.Buffer = defaultBuffer
	}
	if config.ConnectTimeout <= 0 {
		config.ConnectTimeout = defaultConnectTimeout
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Quota == nil {
		config.Quota = sendquota.Default()
	}
	config.Buffer = max(config.Buffer, len(config.Channels)+2)
	config.Scopes = slices.Clone(config.Scopes)
	config.ModeratorChannels = slices.Clone(config.ModeratorChannels)
	config.Channels = slices.Clone(config.Channels)
	config.ExcludedChannels = slices.Clone(config.ExcludedChannels)
	candidate := &Client{config: config, sockets: make(map[*websocket.Conn]struct{}), events: eventstream.New(config.Buffer, nil), acquirePermit: config.Quota.AcquireConnection}
	count := 0
	for _, channel := range config.Channels {
		count += len(candidate.subscriptions(channel))
	}
	if count > maxSubscriptions {
		return nil, fmt.Errorf("EventSub subscription count exceeds %d", maxSubscriptions)
	}
	return candidate, nil
}

// DroppedEvents implements twitch.EventDropCounter: the number of events
// discarded, oldest first, because the consumer could not keep up.
func (c *Client) DroppedEvents() uint64 { return c.events.Dropped() }

func (c *Client) stop() (chan struct{}, chan struct{}) {
	c.mu.Lock()
	c.closed = true
	cancel := c.cancel
	connectDone := c.connectDone
	done := c.done
	sockets := slices.Collect(maps.Keys(c.sockets))
	clear(c.sockets)
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, socket := range sockets {
		_ = socket.CloseNow()
	}
	return connectDone, done
}

func (c *Client) releaseLease() error {
	c.releaseLeaseOnce.Do(func() {
		c.mu.Lock()
		lease := c.lease
		c.lease = nil
		c.mu.Unlock()
		if lease != nil {
			c.leaseErr = lease.Close()
		}
	})
	return c.leaseErr
}

// Close ends the session, waits for an in-flight Connect and the session's
// goroutines, and releases the channel lease. It may be called before
// Connect and more than once.
func (c *Client) Close() error {
	connectDone, done := c.stop()
	if connectDone != nil {
		<-connectDone
		c.mu.Lock()
		done = c.done
		c.mu.Unlock()
	}
	if done != nil {
		<-done
	}
	return c.releaseLease()
}

func abortEventSubConnect(c *Client, conn *websocket.Conn) {
	if conn != nil {
		c.closeSocket(conn)
	}
	c.stop()
	_ = c.releaseLease()
}

// Connect reserves the channels' quota lease, opens the session, creates its
// subscriptions and returns the event stream, closed when the session ends.
// It may be called once: a second call, or a call after Close, fails.
// Cancelling parent ends the session; Close is still required.
func (c *Client) Connect(parent context.Context) (<-chan twitch.Event, error) {
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return nil, errors.New("EventSub Connect called more than once")
	}
	c.started = true
	ctx, cancel := context.WithCancel(parent)
	connectDone := make(chan struct{})
	c.cancel = cancel
	c.connectDone = connectDone
	c.mu.Unlock()
	defer close(connectDone)
	channels := make([]string, 0, len(c.config.Channels))
	for _, channel := range c.config.Channels {
		channels = append(channels, channel.Login)
	}
	lease, err := c.config.Quota.ReserveChannels(ctx, strings.ToLower(c.config.AccountLogin), channels)
	if err != nil {
		c.stop()
		return nil, err
	}
	c.mu.Lock()
	c.lease = lease
	if c.closed {
		c.mu.Unlock()
		_ = c.releaseLease()
		return nil, context.Canceled
	}
	c.mu.Unlock()
	conn, welcome, err := c.welcome(ctx, c.config.URL)
	if err != nil {
		abortEventSubConnect(c, nil)
		return nil, err
	}
	if err = c.subscribeAll(ctx, welcome.Payload.Session.ID); err != nil {
		abortEventSubConnect(c, conn)
		return nil, err
	}
	// emit records a terminal error before queueing it, so TerminalError
	// still reports it if the overflowing stream later drops the event.
	emit := func(event twitch.Event) {
		if event.Kind == twitch.EventError {
			c.setTerminal(event.Err)
		}
		c.events.Emit(ctx, event)
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		abortEventSubConnect(c, conn)
		return nil, context.Canceled
	}
	done := make(chan struct{})
	c.done = done
	c.mu.Unlock()
	go c.run(ctx, conn, welcome, emit, done)
	return c.events.C(), nil
}

func (c *Client) run(ctx context.Context, conn *websocket.Conn, welcome envelope, emit func(twitch.Event), done chan struct{}) {
	var workers sync.WaitGroup
	defer close(done)
	defer c.events.Close()
	defer func() { _ = c.releaseLease() }()
	defer workers.Wait()
	defer c.stop()
	leaseErrors := c.leaseErrors()
	for _, channel := range c.config.Channels {
		emit(twitch.Event{Kind: twitch.EventChannelReady, RoomState: twitch.RoomState{Channel: channel.Login, RoomID: channel.ID}})
	}
	results := make(chan readResult, 8)
	startReader := func(socket *websocket.Conn, keepalive int) {
		workers.Go(func() { readFrames(ctx, socket, keepalive, results) })
	}
	startReader(conn, welcome.Payload.Session.Keepalive)
	handover := make(chan readResult)
	var switching bool
	deliveries := newDeliveryDeduper()
	startHandover := func(target string) {
		switching = true
		workers.Go(func() { c.dialReplacement(ctx, target, handover) })
	}
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-leaseErrors:
			emit(twitch.Event{Kind: twitch.EventError, Err: err})
			return
		case replacement := <-handover:
			switching = false
			if replacement.err != nil {
				emit(c.disconnectEvent("EventSub handover failed", replacement.err))
				return
			}
			conn = replacement.conn // the old socket stays open; see fromReplacedSocket
			startReader(conn, replacement.frame.Payload.Session.Keepalive)
		case result := <-results:
			if result.conn != conn && !c.fromReplacedSocket(result) {
				continue
			}
			if result.err != nil {
				emit(c.disconnectEvent("EventSub connection lost", result.err))
				return
			}
			reconnect := startHandover
			if switching {
				reconnect = nil
			}
			if !c.handleFrame(result.frame, deliveries, emit, reconnect) {
				return
			}
		}
	}
}

func (c *Client) leaseErrors() <-chan error {
	c.mu.Lock()
	lease := c.lease
	c.mu.Unlock()
	if lease == nil {
		return nil
	}
	return lease.Errors()
}

func (c *Client) disconnectEvent(reason string, err error) twitch.Event {
	return twitch.Event{
		Kind: twitch.EventConnection,
		Connection: twitch.ConnectionEvent{
			Type:   twitch.ConnectionEventDisconnect,
			At:     c.config.Now().UTC(),
			Reason: reason,
			Err:    twitch.NewSafeError(reason, err),
		},
	}
}

func (c *Client) handleFrame(frame envelope, deliveries *deliveryDeduper, emit func(twitch.Event), startHandover func(string)) bool {
	switch frame.Metadata.Type {
	case "session_keepalive":
	case "session_reconnect":
		if startHandover == nil {
			return true
		}
		endpoint, err := validateReconnectURL(frame.Payload.Session.Reconnect, c.config.URL)
		if err != nil {
			emit(twitch.Event{Kind: twitch.EventError, Err: err})
			return false
		}
		startHandover(endpoint.String())
	case "revocation":
		status := textsafe.Display(frame.Payload.Subscription.Status)
		emit(twitch.Event{Kind: twitch.EventError, Err: fmt.Errorf("EventSub subscription revoked (%s): %w", status, twitch.ErrAuthFailed)})
		return false
	case "notification":
		if deliveries.firstSeen(frame.Metadata.ID) {
			c.deliverNotification(frame, emit)
		}
	}
	return true
}

// fromReplacedSocket reports whether run should handle result, read from a
// socket a handover replaced. run keeps reading the old socket, because
// notifications Twitch sent on it before the handover may still be in flight,
// so those are kept and everything else is skipped. When its reader ends
// (Twitch closed it, or its keepalive lapsed) the socket is closed.
func (c *Client) fromReplacedSocket(result readResult) bool {
	if result.err != nil {
		c.closeSocket(result.conn)
		return false
	}
	return result.frame.Metadata.Type == "notification"
}

// closeSocket closes socket and stops tracking it.
func (c *Client) closeSocket(socket *websocket.Conn) {
	_ = socket.CloseNow()
	c.mu.Lock()
	delete(c.sockets, socket)
	c.mu.Unlock()
}

// TerminalError preserves fatal capability/protocol failures even under overload.
func (c *Client) TerminalError() error  { c.mu.Lock(); defer c.mu.Unlock(); return c.terminal }
func (c *Client) setTerminal(err error) { c.mu.Lock(); c.terminal = err; c.mu.Unlock() }

// UnavailableChannels reports selected identities absent from the lookup result.
func (c *Client) UnavailableChannels() []string {
	return slices.Clone(c.config.ExcludedChannels)
}
