package chatservice

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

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
