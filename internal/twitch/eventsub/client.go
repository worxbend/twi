// Package eventsub adapts Twitch EventSub WebSocket chat notifications.
package eventsub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventstream"
)

const (
	defaultBuffer         = 128
	defaultConnectTimeout = 30 * time.Second
)

type Channel struct{ Login, ID string }
type Config struct {
	Scopes            []auth.Scope
	ModeratorChannels []string
	ClientID, UserID  string
	AccountLogin      string
	Token             func() string
	Channels          []Channel
	ExcludedChannels  []string
	URL, APIURL       string
	HTTPClient        *http.Client
	Buffer            int
	ConnectTimeout    time.Duration
	// Now stamps connection events. Nil means time.Now.
	Now func() time.Time
}
type Client struct {
	sockets   map[*websocket.Conn]struct{}
	closed    bool
	config    Config
	cancel    context.CancelFunc
	mu        sync.Mutex
	started   bool
	terminal  error
	lease     *sendquota.ChannelLease
	events    *eventstream.Sink
	malformed atomic.Uint64
}

func NewClient(config Config) (*Client, error) {
	if config.AccountLogin == "" || config.ClientID == "" || config.UserID == "" || config.Token == nil || len(config.Channels) == 0 || len(config.Channels) > MaxReadChannels {
		return nil, errors.New("EventSub requires client, user, token and 1 to 42 channels")
	}
	for _, channel := range config.Channels {
		if channel.Login == "" || channel.ID == "" {
			return nil, errors.New("EventSub channels require resolved identity")
		}
	}
	if config.URL == "" {
		config.URL = "wss://eventsub.wss.twitch.tv/ws"
	}
	if config.APIURL == "" {
		config.APIURL = "https://api.twitch.tv/helix/eventsub/subscriptions"
	}
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if config.Buffer <= 0 {
		config.Buffer = defaultBuffer
	}
	if config.ConnectTimeout <= 0 {
		config.ConnectTimeout = defaultConnectTimeout
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	config.Buffer = max(config.Buffer, len(config.Channels)+2)
	config.Scopes = append([]auth.Scope(nil), config.Scopes...)
	config.ModeratorChannels = append([]string(nil), config.ModeratorChannels...)
	config.Channels = append([]Channel(nil), config.Channels...)
	config.ExcludedChannels = append([]string(nil), config.ExcludedChannels...)
	candidate := &Client{config: config, sockets: make(map[*websocket.Conn]struct{}), events: eventstream.New(config.Buffer, nil)}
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

func (c *Client) Close() error {
	c.mu.Lock()
	c.closed = true
	cancel := c.cancel
	sockets := make([]*websocket.Conn, 0, len(c.sockets))
	for socket := range c.sockets {
		sockets = append(sockets, socket)
	}
	lease := c.lease
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, socket := range sockets {
		_ = socket.CloseNow()
	}
	if lease != nil {
		return lease.Close()
	}
	return nil
}

func (c *Client) Connect(parent context.Context) (<-chan twitch.Event, error) {
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return nil, errors.New("EventSub Connect called more than once")
	}
	c.started = true
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	c.mu.Unlock()
	channels := make([]string, 0, len(c.config.Channels))
	for _, channel := range c.config.Channels {
		channels = append(channels, channel.Login)
	}
	lease, err := sendquota.ReserveChannels(ctx, strings.ToLower(c.config.AccountLogin), channels)
	if err != nil {
		cancel()
		return nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = lease.Close()
		return nil, context.Canceled
	}
	c.lease = lease
	c.mu.Unlock()
	conn, welcome, err := c.welcome(ctx, c.config.URL)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	if err = c.subscribeAll(ctx, welcome.Payload.Session.ID); err != nil {
		_ = conn.CloseNow()
		_ = c.Close()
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
	go c.run(ctx, conn, welcome, emit)
	return c.events.C(), nil
}

func (c *Client) run(ctx context.Context, conn *websocket.Conn, welcome envelope, emit func(twitch.Event)) {
	defer c.events.Close()
	defer c.Close()
	defer func() { _ = conn.CloseNow() }()
	for _, channel := range c.config.Channels {
		emit(twitch.Event{Kind: twitch.EventChannelReady, RoomState: twitch.RoomState{Channel: channel.Login, RoomID: channel.ID}})
	}
	results := make(chan readResult, 8)
	go readFrames(ctx, conn, welcome.Payload.Session.Keepalive, results)
	handover := make(chan readResult)
	var switching bool
	deliveries := newDeliveryDeduper()
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-c.lease.Errors():
			emit(twitch.Event{Kind: twitch.EventError, Err: err})
			return
		case replacement := <-handover:
			switching = false
			if replacement.err != nil {
				emit(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect, At: c.config.Now().UTC(), Reason: "EventSub handover failed"}})
				return
			}
			conn = replacement.conn // the old socket stays open until forget; see there
			go readFrames(ctx, conn, replacement.frame.Payload.Session.Keepalive, results)
		case result := <-results:
			if result.conn != conn && result.err != nil {
				c.forget(result.conn) // Twitch closed the replaced socket, or its keepalive lapsed
				continue
			}
			if result.conn != conn && result.frame.Metadata.Type != "notification" {
				continue
			}
			if result.err != nil {
				emit(twitch.Event{Kind: twitch.EventConnection, Connection: twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect, At: c.config.Now().UTC(), Reason: "EventSub connection lost"}})
				return
			}
			frame := result.frame
			switch frame.Metadata.Type {
			case "session_keepalive":
			case "session_reconnect":
				if switching {
					continue
				}
				endpoint, err := validateReconnectURL(frame.Payload.Session.Reconnect, c.config.URL)
				if err != nil {
					emit(twitch.Event{Kind: twitch.EventError, Err: err})
					return
				}
				switching = true
				go c.dialReplacement(ctx, endpoint.String(), handover)
			case "revocation":
				emit(twitch.Event{Kind: twitch.EventError, Err: fmt.Errorf("EventSub subscription revoked (%s): %w", frame.Payload.Subscription.Status, twitch.ErrAuthFailed)})
				return
			case "notification":
				if deliveries.firstSeen(frame.Metadata.ID) {
					c.deliverNotification(frame, emit)
				}
			}
		}
	}
}

// forget closes a socket replaced by a handover once its reader ends and stops
// tracking it. run keeps reading the old socket until then, because
// notifications Twitch sent on it before the handover may still be in flight;
// Twitch closes it, or its keepalive read deadline ends it.
func (c *Client) forget(socket *websocket.Conn) {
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
	return append([]string(nil), c.config.ExcludedChannels...)
}
