// Package chatservice owns a UI-independent live reader and capture health.
package chatservice

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

type Kind string

const (
	EventReceived    Kind = "event"
	EventReady       Kind = "ready"
	EventGap         Kind = "gap"
	EventFailed      Kind = "error"
	EventUnavailable Kind = "unavailable"
)

type Event struct {
	Kind    Kind
	Twitch  twitch.Event
	Channel string
	At      time.Time
	Since   time.Time
	Reason  string
	Lost    uint64
	Err     error
}

// Reader receives normalized events without any send capability.
type Reader interface {
	Connect(context.Context) (<-chan twitch.Event, error)
	Close() error
}

type Config struct {
	Identity func() twitch.TokenIdentity
	// ReaderChanged exposes optional outbound capabilities to the TUI adapter.
	// The service remains the sole transport owner; nil marks teardown.
	// It runs on the service goroutine and must not block: slow work such
	// as network joins belongs on a goroutine the callee owns.
	ReaderChanged      func(Reader)
	Factory            func(context.Context) (Reader, error)
	Channels           []string
	ConnectTimeout     time.Duration
	Buffer             int
	Validate           func(context.Context) error
	ValidationInterval time.Duration
	MaxReconnects      int
	AllowPartial       bool
	// AllowEmptySelection permits the TUI channel picker to start before joining.
	AllowEmptySelection bool
}
type Service struct{ config Config }

func New(config Config) (*Service, error) {
	if config.Factory == nil {
		return nil, errors.New("chat reader factory required")
	}
	selected, err := twitch.ParseChannels(config.Channels)
	if err != nil {
		return nil, err
	}
	config.Channels = make([]string, len(selected))
	for i, channel := range selected {
		config.Channels[i] = channel.String()
	}
	if len(config.Channels) == 0 && !config.AllowEmptySelection || len(config.Channels) > 100 {
		return nil, errors.New("chat reader requires 1 to 100 channels")
	}
	if config.ConnectTimeout <= 0 {
		config.ConnectTimeout = 30 * time.Second
	}
	if config.ValidationInterval <= 0 {
		config.ValidationInterval = time.Hour
	}
	if config.Buffer <= 0 {
		config.Buffer = 128
	}
	if config.MaxReconnects <= 0 {
		config.MaxReconnects = 5
	}
	config.Channels = append([]string(nil), config.Channels...)
	return &Service{config: config}, nil
}

// Identity returns the token identity from Config.Identity, or the zero
// identity when none is configured.
func (s *Service) Identity() twitch.TokenIdentity {
	if s.config.Identity != nil {
		return s.config.Identity()
	}
	return twitch.TokenIdentity{}
}

// SelectedChannels returns a copy of the capture selection.
func (s *Service) SelectedChannels() []string { return append([]string(nil), s.config.Channels...) }

// Run starts a bounded reader. Callers must cancel the context when done.
func (s *Service) Run(ctx context.Context) (<-chan Event, error) {
	startup, cancel := context.WithTimeout(ctx, s.config.ConnectTimeout)
	defer cancel()
	if s.config.Validate != nil {
		if err := s.config.Validate(startup); err != nil {
			return nil, err
		}
	}
	client, err := s.config.Factory(startup)
	if err != nil {
		return nil, err
	}
	session, err := OpenSession(ctx, startup, client)
	if err != nil {
		return nil, fmt.Errorf("chat startup: %w", err)
	}
	upstream := session.Events
	remaining := s.config.ConnectTimeout
	if limit, ok := startup.Deadline(); ok {
		remaining = time.Until(limit)
	}
	if remaining <= 0 {
		_ = session.Close()
		return nil, errors.New("chat startup timed out")
	}
	output := make(chan Event, s.config.Buffer)
	s.readerChanged(client)
	go s.run(ctx, session, upstream, output, remaining)
	return output, nil
}

// readerChanged reports the current reader, or nil at teardown, to
// Config.ReaderChanged when one is set.
func (s *Service) readerChanged(reader Reader) {
	if s.config.ReaderChanged != nil {
		s.config.ReaderChanged(reader)
	}
}

func (s *Service) run(ctx context.Context, session *Session, upstream <-chan twitch.Event, output chan Event, initialTimeout time.Duration) {
	defer close(output)
	defer s.readerChanged(nil)
	st := newRunState(session, upstream, output, s.config.Channels)
	defer func() { _ = st.session.Close() }()
	if s.config.AllowPartial && !st.reportUnavailable(ctx) {
		return
	}
	st.startDeadline(initialTimeout)
	defer st.deadline.Stop()
	validation := time.NewTicker(s.config.ValidationInterval)
	defer validation.Stop()
	dropped := time.NewTicker(100 * time.Millisecond)
	defer dropped.Stop()
	st.loss = newLossCounter()
	for {
		select {
		case <-ctx.Done():
			return
		case <-st.deadline.C:
			if !s.onDeadline(ctx, st) {
				return
			}
		case <-validation.C:
			if !s.onValidate(ctx, st) {
				return
			}
		case <-dropped.C:
			if !st.reportLoss(ctx) {
				return
			}
		case e, ok := <-st.upstream:
			if !s.handleUpstream(ctx, st, e, ok) {
				return
			}
		}
	}
}

// loopAction tells handleUpstream what to do after a connection event.
type loopAction int

const (
	forwardEvent loopAction = iota // keep handling the event, then forward it
	skipEvent                      // the event was consumed; wait for the next one
	stopRun                        // the run must end
)

// onDeadline handles the readiness deadline. A partial capture with at least
// one ready channel excludes the rest and carries on; otherwise the run fails.
func (s *Service) onDeadline(ctx context.Context, st *runState) bool {
	if s.config.AllowPartial && len(st.ready) > 0 {
		if !st.excludeUnready(ctx) {
			return false
		}
		st.initialComplete = true
		return true
	}
	st.emit(ctx, Event{Kind: EventFailed, Err: fmt.Errorf("chat channel readiness timed out after %s", s.config.ConnectTimeout)})
	return false
}

// onValidate re-checks authorization on the validation tick.
func (s *Service) onValidate(ctx context.Context, st *runState) bool {
	if s.config.Validate != nil {
		bounded, cancel := context.WithTimeout(ctx, s.config.ConnectTimeout)
		err := s.config.Validate(bounded)
		cancel()
		if err != nil {
			st.emit(ctx, Event{Kind: EventGap, Reason: "authorization_failed", Err: err})
			st.emit(ctx, Event{Kind: EventFailed, Err: err})
			return false
		}
	}
	return true
}

// handleUpstream handles one receive from the reader's event stream; ok is
// false when the stream closed. False means the run must stop.
func (s *Service) handleUpstream(ctx context.Context, st *runState, e twitch.Event, ok bool) bool {
	if !st.reportLoss(ctx) {
		return false
	}
	if !ok {
		return s.onUpstreamClosed(ctx, st)
	}
	if e.Kind == twitch.EventError || (e.Kind == twitch.EventNotice && e.Notice.AuthFailed) {
		err := e.Err
		if err == nil {
			err = twitch.ErrAuthFailed
		}
		st.emit(ctx, Event{Kind: EventFailed, Err: err})
		return false
	}
	if e.Kind == twitch.EventConnection {
		switch s.onConnection(ctx, st, e.Connection) {
		case stopRun:
			return false
		case skipEvent:
			return true
		}
	}
	if e.Kind == twitch.EventRoomState || e.Kind == twitch.EventChannelReady {
		if !st.markReady(ctx, e.RoomState.Channel) {
			return false
		}
	}
	if e.Kind == twitch.EventNotice {
		for _, channel := range s.config.Channels {
			if twitch.ChannelKey(e.Notice.Channel) == twitch.ChannelKey(channel) {
				st.observed = true
				break
			}
		}
	}
	if e.Kind == twitch.EventMessage || e.Kind == twitch.EventUserNotice || e.Kind == twitch.EventModeration {
		st.observed = true
	}
	return st.emit(ctx, Event{Kind: EventReceived, Twitch: e})
}

// onUpstreamClosed ends the run on a terminal reader error, otherwise
// reports a gap for observed capture and reconnects.
func (s *Service) onUpstreamClosed(ctx context.Context, st *runState) bool {
	if terminal, ok := st.client.(TerminalErrorReporter); ok {
		if err := terminal.TerminalError(); err != nil {
			st.emit(ctx, Event{Kind: EventFailed, Err: err})
			return false
		}
	}
	if st.observed && !st.emit(ctx, Event{Kind: EventGap, Reason: "disconnected"}) {
		return false
	}
	return s.reconnect(ctx, st)
}

// onConnection applies a transport connection event to the run state.
func (s *Service) onConnection(ctx context.Context, st *runState, connection twitch.ConnectionEvent) loopAction {
	switch connection.Type {
	case twitch.ConnectionEventConnect:
		if len(s.config.Channels) == 0 {
			st.retries = 0
			st.deadline.Stop()
		}
	case twitch.ConnectionEventDisconnect:
		if errors.Is(connection.Err, twitch.ErrAuthFailed) {
			st.emit(ctx, Event{Kind: EventFailed, Err: connection.Err})
			return stopRun
		}
		if st.observed && !st.emit(ctx, Event{Kind: EventGap, Reason: "disconnected"}) {
			return stopRun
		}
		if !s.reconnect(ctx, st) {
			return stopRun
		}
		return skipEvent
	case twitch.ConnectionEventReconnect:
		clear(st.ready)
		if st.initialComplete && len(s.config.Channels) > 0 {
			st.deadline.Reset(s.config.ConnectTimeout)
		}
		if st.observed && !st.emit(ctx, Event{Kind: EventGap, Reason: "reconnecting", At: connection.At}) {
			return stopRun
		}
	}
	return forwardEvent
}

// reconnect closes the current transport and dials a replacement with capped
// backoff. False means the run must stop; reconnect has reported why.
func (s *Service) reconnect(ctx context.Context, st *runState) bool {
	_ = st.session.Close()
	s.readerChanged(nil)
	for st.retries < s.config.MaxReconnects {
		st.retries++
		if !st.waitBeforeRetry(ctx) {
			return false
		}
		timeout := s.config.ConnectTimeout
		if !st.initialComplete {
			timeout = min(timeout, time.Until(st.initialDeadline))
			if timeout <= 0 {
				st.emit(ctx, Event{Kind: EventFailed, Err: errors.New("chat startup readiness timed out")})
				return false
			}
		}
		replacement, next, err := s.dial(ctx, timeout)
		if err != nil {

			if errors.Is(err, twitch.ErrAuthFailed) {
				st.emit(ctx, Event{Kind: EventFailed, Err: err})
				return false
			}
			continue
		}
		return s.adopt(ctx, st, replacement, next)
	}
	st.emit(ctx, Event{Kind: EventFailed, Err: errors.New("chat reconnect attempts exhausted")})
	return false
}

// waitBeforeRetry sleeps the backoff for the current attempt. Before startup
// completes, the wait never runs past the initial readiness deadline.
func (st *runState) waitBeforeRetry(ctx context.Context) bool {
	delay := ReconnectDelay(st.retries, 250*time.Millisecond, 16*time.Second)
	if !st.initialComplete {
		remaining := time.Until(st.initialDeadline)
		if remaining <= 0 {
			st.emit(ctx, Event{Kind: EventFailed, Err: errors.New("chat startup readiness timed out")})
			return false
		}
		delay = min(delay, remaining)
	}
	wait := time.NewTimer(delay)
	select {
	case <-ctx.Done():
		wait.Stop()
		return false
	case <-wait.C:
	}
	return true
}

// dial opens a replacement reader and its session within timeout.
func (s *Service) dial(ctx context.Context, timeout time.Duration) (Reader, *Session, error) {
	bounded, cancel := context.WithTimeout(ctx, timeout)
	replacement, err := s.config.Factory(bounded)
	var next *Session
	if err == nil {
		next, err = OpenSession(ctx, bounded, replacement)
	}
	cancel()
	return replacement, next, err
}

// adopt makes a dialled replacement the current transport and restarts
// readiness tracking for it.
func (s *Service) adopt(ctx context.Context, st *runState, replacement Reader, next *Session) bool {
	st.client = replacement
	st.session = next
	s.readerChanged(replacement)
	st.upstream = next.Events
	st.loss = newLossCounter()
	clear(st.ready)
	if s.config.AllowPartial && !st.reportUnavailable(ctx) {
		return false
	}
	if len(s.config.Channels) == 0 {
		st.deadline.Stop()
	} else if st.initialComplete {
		st.deadline.Reset(s.config.ConnectTimeout)
	} else {
		st.deadline.Reset(max(time.Until(st.initialDeadline), time.Nanosecond))
	}
	return true
}
