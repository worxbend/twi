// Package chatservice owns a UI-independent live reader and capture health.
package chatservice

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/twitch"
)

type Kind string

const (
	EventReceived    Kind = "event"
	EventReady       Kind = "ready"
	EventGap         Kind = "gap"
	EventFailed      Kind = "error"
	EventUnavailable Kind = "unavailable"
	EventMalformed   Kind = "malformed"
)

type Event struct {
	Kind    Kind
	Twitch  twitch.Event
	Channel string
	At      time.Time
	Since   time.Time
	// Reason explains why an EventUnavailable channel was excluded.
	Reason string
	// Gap is the cause of an EventGap.
	Gap  GapReason
	Lost uint64
	// Skipped is how many notifications an EventMalformed reports the reader
	// skipped since the previous one.
	Skipped uint64
	Err     error
}

// Reader receives normalized events without any send capability.
type Reader interface {
	Connect(context.Context) (<-chan twitch.Event, error)
	Close() error
}

type Config struct {
	Identity func() auth.TokenIdentity
	// ReaderChanged exposes optional outbound capabilities to the TUI adapter.
	// The service remains the sole transport owner; nil marks teardown.
	// It runs on the service goroutine and must not block: slow work such
	// as network joins belongs on a goroutine the callee owns.
	ReaderChanged      func(Reader)
	Factory            func(context.Context) (Reader, error)
	Channels           []twitch.Channel
	ConnectTimeout     time.Duration
	Buffer             int
	Validate           func(context.Context) error
	ValidationInterval time.Duration
	// MaxReconnects bounds the reconnect attempts the run makes before the
	// selection is ready again, and the run fails once they are used up.
	// Zero is 5, which headless readers keep. The TUI passes math.MaxInt and
	// reconnects until its context ends (ADR 0010). An authentication
	// failure or a reader's TerminalError ends the run whatever the budget.
	MaxReconnects int
	AllowPartial  bool
	// AllowEmptySelection permits the TUI channel picker to start before joining.
	AllowEmptySelection bool
}
type Service struct{ config Config }

func New(config Config) (*Service, error) {
	if config.Factory == nil {
		return nil, errors.New("chat reader factory required")
	}
	selected, err := uniqueChannels(config.Channels)
	if err != nil {
		return nil, err
	}
	config.Channels = selected
	if len(config.Channels) == 0 && !config.AllowEmptySelection || len(config.Channels) > twitch.MaxJoinedChannels {
		return nil, fmt.Errorf("chat reader requires 1 to %d channels", twitch.MaxJoinedChannels)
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
	return &Service{config: config}, nil
}

// uniqueChannels copies the selection without repeats, in input order. The
// copy keeps the caller's slice out of the running service. A zero Channel is
// a caller bug: readiness would wait on a room that does not exist.
func uniqueChannels(channels []twitch.Channel) ([]twitch.Channel, error) {
	unique := make([]twitch.Channel, 0, len(channels))
	seen := make(map[twitch.Channel]bool, len(channels))
	for _, channel := range channels {
		if !channel.Valid() {
			return nil, twitch.ErrInvalidChannel
		}
		if !seen[channel] {
			seen[channel] = true
			unique = append(unique, channel)
		}
	}
	return unique, nil
}

// Identity returns the token identity from Config.Identity, or the zero
// identity when none is configured.
func (s *Service) Identity() auth.TokenIdentity {
	if s.config.Identity != nil {
		return s.config.Identity()
	}
	return auth.TokenIdentity{}
}

// SelectedChannels returns a copy of the capture selection.
func (s *Service) SelectedChannels() []twitch.Channel {
	return slices.Clone(s.config.Channels)
}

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
	var validationWG sync.WaitGroup
	defer validationWG.Wait()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	defer s.readerChanged(nil)
	st := newRunState(session, upstream, output, s.config.Channels)
	defer func() { _ = st.session.Close() }()
	if s.config.AllowPartial && !st.reportUnavailable(ctx) {
		return
	}
	st.startDeadline(initialTimeout)
	defer st.deadline.Stop()
	validationErr := s.startValidationLoop(runCtx, &validationWG)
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
		case err := <-validationErr:
			if ctx.Err() != nil {
				return
			}
			st.emit(ctx, Event{Kind: EventGap, Gap: GapAuthorizationFailed, Err: err})
			st.emit(ctx, Event{Kind: EventFailed, Err: err})
			return
		case <-dropped.C:
			if !st.reportCounters(ctx) {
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
// one ready channel excludes the rest and carries on; otherwise the run fails
// with an error that names the channels still waiting.
func (s *Service) onDeadline(ctx context.Context, st *runState) bool {
	if s.config.AllowPartial && len(st.ready) > 0 {
		if !st.excludeUnready(ctx) {
			return false
		}
		st.initialComplete = true
		return true
	}
	waiting := ""
	if unready := st.unready(); len(unready) > 0 {
		waiting = ": " + strings.Join(unready, ", ")
	}
	st.emit(ctx, Event{Kind: EventFailed, Err: fmt.Errorf("chat channel readiness timed out after %s%s", s.config.ConnectTimeout, waiting)})
	return false
}

// startValidationLoop runs periodic OAuth re-validation on a single
// Service.run-owned goroutine so slow validation I/O never stalls st.upstream.
// At most one validation runs at a time. A failure that validationEndsRun
// accepts is sent on the buffered-1 channel before the goroutine returns;
// any other failure is a transient outage, and the next tick checks again.
func (s *Service) startValidationLoop(ctx context.Context, wg *sync.WaitGroup) <-chan error {
	if s.config.Validate == nil {
		return nil
	}
	failed := make(chan error, 1)
	wg.Go(func() {
		ticker := time.NewTicker(s.config.ValidationInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				bounded, cancel := context.WithTimeout(ctx, s.config.ConnectTimeout)
				err := s.config.Validate(bounded)
				cancel()
				if err != nil && validationEndsRun(err) {
					if ctx.Err() == nil {
						failed <- err
					}
					return
				}
			}
		}
	})
	return failed
}

// validationEndsRun reports whether a periodic validation error ends the
// run. Twitch rejecting the token does (twitch.IsAuthError: an expired or
// revoked token, another account or client, a missing scope), and so does a
// private credential store failure during a refresh, such as a rotated token
// it could not save: docs/auth.md has these commands fail rather than claim
// a durable rotation. Anything else, such as a network failure or a Twitch
// 5xx, is a transient outage that must not end the capture.
func validationEndsRun(err error) bool {
	return twitch.IsAuthError(err) || errors.Is(err, auth.ErrCredentialStore)
}

// handleUpstream handles one receive from the reader's event stream; ok is
// false when the stream closed. False means the run must stop.
func (s *Service) handleUpstream(ctx context.Context, st *runState, e twitch.Event, ok bool) bool {
	if !st.reportCounters(ctx) {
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
			if twitch.ChannelKey(e.Notice.Channel) == channel.String() {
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
	return s.reconnectAfterDisconnect(ctx, st)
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
		if !s.reconnectAfterDisconnect(ctx, st) {
			return stopRun
		}
		return skipEvent
	case twitch.ConnectionEventReconnect:
		clear(st.ready)
		if st.initialComplete && len(s.config.Channels) > 0 {
			st.deadline.Reset(s.config.ConnectTimeout)
		}
		if !st.observedGap(ctx, GapReconnecting, connection.At) {
			return stopRun
		}
	}
	return forwardEvent
}
