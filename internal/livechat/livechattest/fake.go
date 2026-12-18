// Package livechattest provides a scripted livechat Source and Sender for
// app and cli tests. Production code must not import it (ADR 0011).
package livechattest

import (
	"context"
	"errors"
	"sync"

	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

// ErrClosed and ErrBufferFull are what the test-side helpers, the Feed* and
// Queue* methods, return. Send and Reconnect return the live sources'
// sentinels instead, so a test sees the errors production code handles.
var (
	// ErrClosed is a Feed* or Queue* call after Close.
	ErrClosed = errors.New("fake chat client closed")
	// ErrBufferFull is a Feed* call whose stream buffer is full.
	ErrBufferFull = errors.New("fake chat client buffer full")
)

// Fake is a livechat.Source and livechat.Sender whose streams a test feeds
// and whose send and reconnect results a test queues.
type Fake struct {
	messages chan twitch.ChatMessage
	states   chan livechat.ConnectionState

	mu               sync.Mutex
	closed           bool
	sends            []livechat.SendRequest
	results          []sendResult
	reconnects       int
	reconnectResults []error
}

var (
	_ livechat.Source      = (*Fake)(nil)
	_ livechat.Sender      = (*Fake)(nil)
	_ livechat.Reconnector = (*Fake)(nil)
)

type sendResult struct {
	result livechat.SendResult
	err    error
}

// NewFake returns a fake whose two streams hold buffer items each.
func NewFake(buffer int) *Fake {
	if buffer < 0 {
		buffer = 0
	}
	return &Fake{
		messages: make(chan twitch.ChatMessage, buffer),
		states:   make(chan livechat.ConnectionState, buffer),
	}
}

func (c *Fake) Messages() <-chan twitch.ChatMessage {
	return c.messages
}

func (c *Fake) ConnectionStates() <-chan livechat.ConnectionState {
	return c.states
}

// Send records req and returns the next queued result, or a zero result.
// After Close it is livechat.ErrDisconnected, as from IRCSource.
func (c *Fake) Send(ctx context.Context, req livechat.SendRequest) (livechat.SendResult, error) {
	if err := ctx.Err(); err != nil {
		return livechat.SendResult{}, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return livechat.SendResult{}, livechat.ErrDisconnected
	}

	c.sends = append(c.sends, req)
	if len(c.results) == 0 {
		return livechat.SendResult{}, nil
	}

	next := c.results[0]
	c.results = c.results[1:]
	return next.result, next.err
}

// Close closes both streams once; later calls return nil.
func (c *Fake) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}
	c.closed = true
	close(c.messages)
	close(c.states)
	return nil
}

// Reconnect counts the call and returns the next queued error, or nil.
// After Close it is livechat.ErrClosed, as from the live sources.
func (c *Fake) Reconnect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return livechat.ErrClosed
	}

	c.reconnects++
	if len(c.reconnectResults) == 0 {
		return nil
	}
	err := c.reconnectResults[0]
	c.reconnectResults = c.reconnectResults[1:]
	return err
}

// FeedMessage offers msg to the message stream without blocking.
func (c *Fake) FeedMessage(msg twitch.ChatMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}

	select {
	case c.messages <- msg:
		return nil
	default:
		return ErrBufferFull
	}
}

// FeedConnectionState offers state to the state stream without blocking.
func (c *Fake) FeedConnectionState(state livechat.ConnectionState) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}

	select {
	case c.states <- state:
		return nil
	default:
		return ErrBufferFull
	}
}

// QueueSendResult sets what the next unanswered Send returns.
func (c *Fake) QueueSendResult(result livechat.SendResult, err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	c.results = append(c.results, sendResult{result: result, err: err})
	return nil
}

// QueueReconnectError sets what the next unanswered Reconnect returns.
func (c *Fake) QueueReconnectError(err error) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return ErrClosed
	}
	c.reconnectResults = append(c.reconnectResults, err)
	return nil
}

// SentRequests returns a copy of every request Send recorded.
func (c *Fake) SentRequests() []livechat.SendRequest {
	c.mu.Lock()
	defer c.mu.Unlock()

	sends := make([]livechat.SendRequest, len(c.sends))
	copy(sends, c.sends)
	return sends
}

func (c *Fake) ReconnectCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.reconnects
}
