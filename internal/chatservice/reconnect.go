package chatservice

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// reconnectAfterDisconnect reports a disconnected gap when capture was
// observed, then reconnects. False means the run must stop.
func (s *Service) reconnectAfterDisconnect(ctx context.Context, st *runState) bool {
	if !st.observedGap(ctx, GapDisconnected, time.Time{}) {
		return false
	}
	return s.reconnect(ctx, st)
}

// reconnect closes the current transport and dials a replacement with capped
// backoff. False means the run must stop; reconnect has reported why.
func (s *Service) reconnect(ctx context.Context, st *runState) bool {
	_ = st.session.Close()
	s.readerChanged(nil)
	var lastErr error
	for st.retries < s.config.MaxReconnects {
		st.retries++
		if !st.waitBeforeRetry(ctx) {
			return false
		}
		timeout, ok := st.withinStartup(ctx, s.config.ConnectTimeout)
		if !ok {
			return false
		}
		replacement, next, err := s.dial(ctx, timeout)
		if err != nil {
			if errors.Is(err, twitch.ErrAuthFailed) {
				st.emit(ctx, Event{Kind: EventFailed, Err: err})
				return false
			}
			lastErr = err
			continue
		}
		return s.adopt(ctx, st, replacement, next)
	}
	err := errors.New("chat reconnect attempts exhausted")
	if lastErr != nil {
		err = twitch.NewSafeError("chat reconnect attempts exhausted", lastErr)
	}
	st.emit(ctx, Event{Kind: EventFailed, Err: err})
	return false
}

// waitBeforeRetry sleeps the backoff for the current attempt. Before startup
// completes, the wait never runs past the initial readiness deadline.
func (st *runState) waitBeforeRetry(ctx context.Context) bool {
	delay, ok := st.withinStartup(ctx, ReconnectDelay(st.retries, 250*time.Millisecond, 16*time.Second))
	if !ok {
		return false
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

// withinStartup caps limit at the time left before the initial readiness
// deadline, until startup completes. False means the deadline has passed;
// withinStartup has reported the startup failure and the run must stop.
func (st *runState) withinStartup(ctx context.Context, limit time.Duration) (time.Duration, bool) {
	if st.initialComplete {
		return limit, true
	}
	remaining := time.Until(st.initialDeadline)
	if remaining <= 0 {
		st.emit(ctx, Event{Kind: EventFailed, Err: errors.New("chat startup readiness timed out")})
		return 0, false
	}
	return min(limit, remaining), true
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
	st.malformed = malformedCounter{}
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
