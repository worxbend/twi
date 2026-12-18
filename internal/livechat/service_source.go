package livechat

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
)

// ServiceSource adapts the common live service into terminal channels.
// Automatic readiness/retries/gaps stay in chatservice; manual reconnect replaces
// the entire service generation after stopping its predecessor.
//
// Channel ownership: the source owns its five output streams. Senders are the
// current generation's event goroutine; start and Reconnect, under the
// lifecycle lock or before the constructor returns; and a wrapping
// IRCSource's rejoin goroutines, which it waits for before Close. Only
// Close closes the streams, once it holds the lifecycle lock and the event
// goroutine has exited.
type ServiceSource struct {
	factory        func(context.Context) (*chatservice.Service, error)
	parent         context.Context
	lifetimeCancel context.CancelFunc
	recorder       Recorder
	transport      automation.Transport
	streams        sourceStreams
	counters       lossCounters
	lifecycle      sync.Mutex
	mu             sync.Mutex
	gen            generationState
	once           sync.Once
}

// The shell finds these capabilities by type assertion, so a renamed method
// would switch one off silently.
var (
	_ Source                       = (*ServiceSource)(nil)
	_ MalformedNotificationCounter = (*ServiceSource)(nil)
	_ MembershipSource             = (*ServiceSource)(nil)
	_ MessageDropCounter           = (*ServiceSource)(nil)
	_ ModerationSource             = (*ServiceSource)(nil)
	_ UserStateSource              = (*ServiceSource)(nil)
	_ Reconnector                  = (*ServiceSource)(nil)
)

// sourceStreams holds the five output streams owned by a ServiceSource.
type sourceStreams struct {
	messages    chan twitch.ChatMessage
	states      chan ConnectionState
	moderations moderationOutbox
	users       chan twitch.UserState
	memberships chan twitch.MembershipEvent
}

func newSourceStreams() sourceStreams {
	return sourceStreams{
		messages:    make(chan twitch.ChatMessage, chatSourceBuffer),
		states:      make(chan ConnectionState, chatSourceBuffer),
		moderations: moderationOutbox{events: make(chan twitch.ModerationEvent, chatSourceBuffer)},
		users:       make(chan twitch.UserState, chatSourceBuffer),
		memberships: make(chan twitch.MembershipEvent, chatSourceBuffer),
	}
}

func (s *sourceStreams) close() {
	close(s.messages)
	close(s.states)
	close(s.moderations.events)
	close(s.users)
	close(s.memberships)
}

// generationState holds the per-generation fields guarded by ServiceSource.mu.
type generationState struct {
	cancel        context.CancelFunc
	stopped       chan struct{}
	closed        bool
	identity      auth.TokenIdentity
	readyChannels map[string]bool
}

// lossCounters count what a ServiceSource could not deliver to the UI.
type lossCounters struct {
	dropped   atomic.Uint64 // messages and moderations the UI streams could not take
	malformed atomic.Uint64 // notifications the transport skipped as malformed
}

const (
	// chatSourceBuffer is the capacity of each output stream.
	chatSourceBuffer = 128
)

// NewServiceSource starts the first service generation. ctx bounds
// startup and the source's lifetime; Close ends it earlier.
func NewServiceSource(ctx context.Context, factory func(context.Context) (*chatservice.Service, error), transport automation.Transport, recorder Recorder) (*ServiceSource, error) {
	lifetime, lifetimeCancel := context.WithCancel(ctx)
	c := &ServiceSource{
		lifetimeCancel: lifetimeCancel,
		factory:        factory,
		parent:         lifetime,
		recorder:       recorder,
		transport:      transport,
		streams:        newSourceStreams(),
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

// Messages and the other stream accessors return channels that stay open
// across reconnects. DroppedMessages and MalformedNotifications count, since
// the source started, what it could not deliver: events lost to a slow
// consumer or upstream, and notifications skipped as malformed.
func (c *ServiceSource) Messages() <-chan twitch.ChatMessage      { return c.streams.messages }
func (c *ServiceSource) ConnectionStates() <-chan ConnectionState { return c.streams.states }
func (c *ServiceSource) Moderations() <-chan twitch.ModerationEvent {
	return c.streams.moderations.events
}
func (c *ServiceSource) UserStates() <-chan twitch.UserState        { return c.streams.users }
func (c *ServiceSource) Memberships() <-chan twitch.MembershipEvent { return c.streams.memberships }
func (c *ServiceSource) DroppedMessages() uint64                    { return c.counters.dropped.Load() }
func (c *ServiceSource) MalformedNotifications() uint64             { return c.counters.malformed.Load() }
func (c *ServiceSource) emitState(ctx context.Context, state ConnectionState) {
	if criticalConnectionState(state.Status) && c.parent != nil {
		ctx = c.parent
	}
	emitConnectionState(ctx, c.streams.states, state)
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
// goroutine. It fails with ErrClosed once Close has begun.
func (c *ServiceSource) start(startup context.Context) error {
	run, cancel := context.WithCancel(c.parent)
	service, events, err := c.openService(startup, run, cancel)
	if err != nil {
		cancel()
		return err
	}
	done := make(chan struct{})
	c.mu.Lock()
	if c.gen.closed {
		c.mu.Unlock()
		cancel()
		drain(events)
		return ErrClosed
	}
	c.gen.readyChannels = map[string]bool{}
	c.gen.identity = service.Identity()
	c.gen.cancel = cancel
	c.gen.stopped = done
	c.mu.Unlock()
	c.emitState(run, ConnectionState{Status: ConnectionConnecting, Detail: "connecting to Twitch " + string(c.transport), At: time.Now()})
	go c.runLoop(run, cancel, events, done)
	return nil
}

// openService builds the service under startup and runs it under run. The
// caller cancels run when it fails. If startup ends while Run succeeds,
// openService stops the service and drains its stream itself.
func (c *ServiceSource) openService(startup, run context.Context, cancel context.CancelFunc) (*chatservice.Service, <-chan chatservice.Event, error) {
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
// stream closes, cancels and drains the generation so even a panic tears it
// down immediately, then ends recorder coverage and closes done.
func (c *ServiceSource) runLoop(run context.Context, cancel context.CancelFunc, events <-chan chatservice.Event, done chan<- struct{}) {
	defer close(done)
	defer func() {
		if c.recorder != nil {
			c.recorder.Stop(time.Now().UTC())
		}
	}()
	defer func() {
		cancel()
		drain(events)
	}()
	defer func() {
		noteConnectionPanic(recover(), func(state ConnectionState) { c.emitState(run, state) })
	}()
	for {
		select {
		case <-run.Done():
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
func (c *ServiceSource) Reconnect(ctx context.Context) error {
	// A dead request must not tear down the session it can never replace.
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.lifecycle.TryLock() {
		return ErrReconnectInProgress
	}
	defer c.lifecycle.Unlock()
	c.mu.Lock()
	closed, cancel, done := c.gen.closed, c.gen.cancel, c.gen.stopped
	c.mu.Unlock()
	if closed {
		return ErrClosed
	}
	cancel()
	<-done // the old generation's runLoop has ended its recorder coverage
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
func (c *ServiceSource) Close() error {
	c.once.Do(func() {
		// Cancel before taking the lifecycle lock: an in-flight reconnect may be
		// blocked in transport startup while holding that lock.
		c.mu.Lock()
		c.gen.closed = true
		c.lifetimeCancel()
		if c.gen.cancel != nil {
			c.gen.cancel()
		}
		c.mu.Unlock()
		c.lifecycle.Lock()
		defer c.lifecycle.Unlock()
		c.mu.Lock()
		cancel, done := c.gen.cancel, c.gen.stopped
		c.mu.Unlock()
		if cancel != nil {
			cancel()
			<-done
		}
		c.streams.close()
	})
	return nil
}

// channelJoined resumes capture of a channel joined at runtime.
func (c *ServiceSource) channelJoined(channel string) {
	if c.recorder != nil {
		c.recorder.JoinChannel(twitch.ChannelKey(channel))
	}
}

// channelParted forgets a channel's readiness and ends its capture.
func (c *ServiceSource) channelParted(channel string) {
	key := twitch.ChannelKey(channel)
	c.mu.Lock()
	delete(c.gen.readyChannels, key)
	c.mu.Unlock()
	if c.recorder != nil {
		c.recorder.PartChannel(key, time.Now().UTC())
	}
}

// Identity is the token identity of the current service generation.
func (c *ServiceSource) Identity() auth.TokenIdentity {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen.identity
}
