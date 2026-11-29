package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
)

// ServiceChatSource adapts the common live service into terminal channels.
// Automatic readiness/retries/gaps stay in chatservice; manual reconnect replaces
// the entire service generation after stopping its predecessor.
//
// Channel ownership: the source owns its five output streams. Senders are the
// current generation's event goroutine; start and Reconnect, under the
// lifecycle lock or before the constructor returns; and a wrapping
// ServiceIRCClient's rejoin goroutines, which it waits for before Close. Only
// Close closes the streams, once it holds the lifecycle lock and the event
// goroutine has exited.
type ServiceChatSource struct {
	factory         func(context.Context) (*chatservice.Service, error)
	parent          context.Context
	lifetimeCancel  context.CancelFunc
	recorder        ChatRecorder
	messages        chan twitch.ChatMessage
	states          chan ConnectionState
	moderations     moderationOutbox
	users           chan twitch.UserState
	memberships     chan twitch.MembershipEvent
	counters        lossCounters
	lifecycle       sync.Mutex
	mu              sync.Mutex
	cancel          context.CancelFunc
	stopped         chan struct{}
	closed          bool
	once            sync.Once
	transport       automation.Transport
	identity        twitch.TokenIdentity
	captureChannels map[string]bool
	disabledCapture map[string]bool
	readyChannels   map[string]bool
}

// lossCounters count what a ServiceChatSource could not deliver to the UI.
type lossCounters struct {
	dropped   atomic.Uint64 // messages and moderations the UI streams could not take
	malformed atomic.Uint64 // notifications the transport skipped as malformed
}

const (
	// chatSourceBuffer is the capacity of each output stream.
	chatSourceBuffer = 128
	// recorderFlushTimeout bounds the coverage-end call made after an event
	// goroutine's run context is already done.
	recorderFlushTimeout = 3 * time.Second
)

// NewServiceChatSource starts the first service generation. ctx bounds
// startup and the source's lifetime; Close ends it earlier.
func NewServiceChatSource(ctx context.Context, factory func(context.Context) (*chatservice.Service, error), transport automation.Transport, recorder ChatRecorder) (*ServiceChatSource, error) {
	lifetime, lifetimeCancel := context.WithCancel(ctx)
	c := &ServiceChatSource{
		lifetimeCancel:  lifetimeCancel,
		factory:         factory,
		parent:          lifetime,
		recorder:        recorder,
		transport:       transport,
		messages:        make(chan twitch.ChatMessage, chatSourceBuffer),
		states:          make(chan ConnectionState, chatSourceBuffer),
		moderations:     moderationOutbox{events: make(chan twitch.ModerationEvent, chatSourceBuffer)},
		users:           make(chan twitch.UserState, chatSourceBuffer),
		memberships:     make(chan twitch.MembershipEvent, chatSourceBuffer),
		disabledCapture: map[string]bool{},
	}
	if factory == nil {
		lifetimeCancel()
		return nil, errors.New("live service factory required")
	}
	if err := c.start(ctx); err != nil {
		lifetimeCancel()
		return nil, credentialRedactedError(err)
	}
	return c, nil
}
func (c *ServiceChatSource) Messages() <-chan twitch.ChatMessage        { return c.messages }
func (c *ServiceChatSource) ConnectionStates() <-chan ConnectionState   { return c.states }
func (c *ServiceChatSource) Moderations() <-chan twitch.ModerationEvent { return c.moderations.events }
func (c *ServiceChatSource) UserStates() <-chan twitch.UserState        { return c.users }
func (c *ServiceChatSource) Memberships() <-chan twitch.MembershipEvent { return c.memberships }
func (c *ServiceChatSource) DroppedMessages() uint64                    { return c.counters.dropped.Load() }
func (c *ServiceChatSource) MalformedNotifications() uint64             { return c.counters.malformed.Load() }
func (c *ServiceChatSource) emitState(ctx context.Context, state ConnectionState) {
	if criticalConnectionState(state.Status) && c.parent != nil {
		ctx = c.parent
	}
	emitConnectionState(ctx, c.states, state)
}

func criticalConnectionState(status ConnectionStatus) bool {
	switch status {
	case ConnectionFailed, ConnectionClosed, ConnectionDisconnected, ConnectionReconnecting:
		return true
	}
	return false
}

// Terminal/health failures cannot disappear behind stale connected states.
// These streams are buffered and their owner closes them after emitters stop.
func emitConnectionState(ctx context.Context, states chan ConnectionState, state ConnectionState) {
	for {
		if ctx.Err() != nil {
			return
		}
		select {
		case states <- state:
			return
		default:
		}
		if !criticalConnectionState(state.Status) || cap(states) == 0 {
			return
		}
		select {
		case <-states:
		default:
		}
	}
}

// start opens a service generation and hands its events to a new event
// goroutine. It fails with ErrLiveChatClientClosed once Close has begun.
func (c *ServiceChatSource) start(startup context.Context) error {
	run, cancel := context.WithCancel(c.parent)
	service, events, err := c.openService(startup, run, cancel)
	if err != nil {
		cancel()
		return err
	}
	selected := map[string]bool{}
	for _, channel := range service.SelectedChannels() {
		selected[channel.String()] = true
	}
	done := make(chan struct{})
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		cancel()
		drain(events)
		return ErrLiveChatClientClosed
	}
	c.captureChannels = selected
	c.readyChannels = map[string]bool{}
	c.identity = service.Identity()
	c.cancel = cancel
	c.stopped = done
	c.mu.Unlock()
	c.emitState(run, ConnectionState{Status: ConnectionConnecting, Detail: "connecting to Twitch " + string(c.transport), At: time.Now()})
	go c.runLoop(run, events, done)
	return nil
}

// openService builds the service under startup and runs it under run. The
// caller cancels run when it fails. If startup ends while Run succeeds,
// openService stops the service and drains its stream itself.
func (c *ServiceChatSource) openService(startup, run context.Context, cancel context.CancelFunc) (*chatservice.Service, <-chan chatservice.Event, error) {
	bounded, cancelBounded := context.WithCancel(startup)
	stopLifetime := context.AfterFunc(run, cancelBounded)
	defer stopLifetime()
	defer cancelBounded()
	service, err := c.factory(bounded)
	if err != nil {
		return nil, nil, err
	}
	if err := startup.Err(); err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(bounded, cancel)
	events, err := service.Run(run)
	stop()
	if bounded.Err() != nil {
		if err == nil {
			cancel()
			drain(events)
		}
		return nil, nil, bounded.Err()
	}
	if err != nil {
		return nil, nil, err
	}
	return service, events, nil
}

// runLoop is one generation's event goroutine. It ends when run ends or the
// stream closes, then ends recorder coverage and closes done. run is done by
// then, so the coverage-end call gets its own deadline.
func (c *ServiceChatSource) runLoop(run context.Context, events <-chan chatservice.Event, done chan<- struct{}) {
	defer close(done)
	defer func() {
		if c.recorder == nil {
			return
		}
		end, cancel := context.WithTimeout(context.Background(), recorderFlushTimeout)
		defer cancel()
		if err := c.recorder.Lost(end, time.Now().UTC()); err != nil {
			c.recorder.Fail(err)
		}
	}()
	for {
		select {
		case <-run.Done():
			drain(events)
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			c.handle(run, event)
		}
	}
}

// drain discards ch until its sender closes it.
func drain[T any](ch <-chan T) {
	for range ch {
	}
}

// Reconnect stops the current generation and starts a new one. It returns
// ErrReconnectInProgress while another reconnect runs.
func (c *ServiceChatSource) Reconnect(ctx context.Context) error {
	// A dead request must not tear down the session it can never replace.
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.lifecycle.TryLock() {
		return ErrReconnectInProgress
	}
	defer c.lifecycle.Unlock()
	c.mu.Lock()
	closed, cancel, done := c.closed, c.cancel, c.stopped
	c.mu.Unlock()
	if closed {
		return ErrLiveChatClientClosed
	}
	cancel()
	<-done
	if c.recorder != nil {
		if err := c.recorder.Lost(ctx, time.Now().UTC()); err != nil {
			c.recorder.Fail(err)
		}
	}
	c.emitState(ctx, ConnectionState{Status: ConnectionReconnecting, Detail: "restarting Twitch " + string(c.transport), At: time.Now()})
	if err := c.start(ctx); err != nil {
		safe := credentialSafeError(err)
		c.emitState(ctx, ConnectionState{Status: ConnectionFailed, Detail: safe.Error(), Err: safe, At: time.Now()})
		return safe
	}
	return nil
}

// Close stops the current generation, waits for its event goroutine and
// closes every output stream. It is idempotent and always returns nil.
func (c *ServiceChatSource) Close() error {
	c.once.Do(func() {
		// Cancel before taking the lifecycle lock: an in-flight reconnect may be
		// blocked in transport startup while holding that lock.
		c.mu.Lock()
		c.closed = true
		c.lifetimeCancel()
		if c.cancel != nil {
			c.cancel()
		}
		c.mu.Unlock()
		c.lifecycle.Lock()
		defer c.lifecycle.Unlock()
		c.mu.Lock()
		cancel, done := c.cancel, c.stopped
		c.mu.Unlock()
		if cancel != nil {
			cancel()
			<-done
		}
		close(c.messages)
		close(c.states)
		close(c.moderations.events)
		close(c.users)
		close(c.memberships)
	})
	return nil
}

func (c *ServiceChatSource) captureSelected(channel string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := twitch.ChannelKey(channel)
	return c.captureChannels[key] && !c.disabledCapture[key]
}
func (c *ServiceChatSource) setCaptureSelected(ctx context.Context, channel string, enabled bool) {
	c.mu.Lock()
	key := twitch.ChannelKey(channel)
	c.disabledCapture[key] = !enabled
	if !enabled {
		delete(c.readyChannels, key)
	}
	selected := c.captureChannels[key]
	c.mu.Unlock()
	if !enabled && selected && c.recorder != nil {
		if err := c.recorder.ChannelLost(ctx, key, time.Now().UTC()); err != nil {
			c.recorder.Fail(err)
		}
	}
}

func (c *ServiceChatSource) Identity() twitch.TokenIdentity {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.identity
}
