package replay

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// follow polls for records appended after the snapshot until ctx ends, the
// sink stops, Idle passes without a delivery, or Until is reached and
// settled.
func (s *session) follow(ctx context.Context) error {
	s.q.Last = 0
	s.q.ChannelStarts = nil
	ticker := time.NewTicker(followPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if done, err := s.poll(ctx); done || err != nil {
				return err
			}
		}
	}
}

// poll is one follow step. done reports that the follow ended.
func (s *session) poll(ctx context.Context) (done bool, err error) {
	if s.req.Idle > 0 && s.clock().Sub(s.lastOutput) >= s.req.Idle {
		return true, nil
	}
	if err = s.r.ValidatePosition(ctx, s.position); err != nil {
		return true, failCursorOrRead(err)
	}
	if done, err = s.atUntil(ctx); done || err != nil {
		return true, err
	}
	if err = s.checkCapture(ctx); err != nil {
		return true, err
	}
	records, next, err := s.r.ReadAfter(ctx, s.q, s.position, pageSize)
	if err != nil {
		return true, fail(CauseRead, err)
	}
	if done, err = s.emit(ctx, records); done || err != nil {
		return true, err
	}
	if next == s.position {
		// Nothing new: the position is checkpointed already. A sink such as
		// consume --cursor-file would rewrite the same cursor every poll.
		return false, nil
	}
	s.position = next
	if err = s.checkpoint(s.position); err != nil {
		return true, err
	}
	return false, nil
}

// checkCapture warns once per distinct issue while a recorder is not live or
// coverage since the run's start has a gap, and stops the follow on one
// unless the query allows partial history.
func (s *session) checkCapture(ctx context.Context) error {
	now := s.clock()
	healthErr := s.cov.Healthy(ctx, s.q.Channels, now)
	coverageErr := s.cov.CheckCoverage(ctx, s.q.Channels, s.req.Start, now)
	for _, issue := range []error{healthErr, coverageErr} {
		if issue == nil {
			continue
		}
		if !errors.Is(issue, history.ErrIncomplete) {
			return fail(CauseRead, issue)
		}
		if issue.Error() != s.lastWarning {
			s.sink.Warn(CauseCaptureGap, issue)
			s.lastWarning = issue.Error()
		}
		if !s.q.AllowPartial {
			return fail(CauseCaptureGap, issue)
		}
	}
	return nil
}

// atUntil ends the follow once Until has passed and no live recorder can
// still store a record received before it. Until then the follow goes on:
// a recorder commits its batches asynchronously, so such a record can
// become durable after Until.
func (s *session) atUntil(ctx context.Context) (done bool, err error) {
	if s.q.Until.IsZero() || s.clock().Before(s.q.Until) {
		return false, nil
	}
	settled, err := s.settled(ctx)
	if err != nil {
		return true, err
	}
	if !settled {
		return false, nil
	}
	return true, s.finish(ctx)
}

// settled reports whether each channel's recorder has heartbeated at or
// after Until, or no recorder of it is live any more. A recorder
// heartbeats only once every record handed to it before the heartbeat is
// durable, and ends coverage only after storing what it holds (ADR 0008),
// so neither can still store a record received before Until. Healthy at
// Until+HeartbeatFreshness counts exactly the recorders that heartbeated at
// or after Until.
func (s *session) settled(ctx context.Context) (bool, error) {
	for _, channel := range s.q.Channels {
		past, err := s.healthy(ctx, channel, s.q.Until.Add(history.HeartbeatFreshness))
		if err != nil {
			return false, err
		}
		if past {
			continue
		}
		live, err := s.healthy(ctx, channel, s.clock())
		if err != nil || live {
			return false, err
		}
	}
	return true, nil
}

// healthy is Healthy for one channel. An incomplete answer is false, not
// an error.
func (s *session) healthy(ctx context.Context, channel string, at time.Time) (bool, error) {
	err := s.cov.Healthy(ctx, []string{channel}, at)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, history.ErrIncomplete) {
		return false, nil
	}
	return false, fail(CauseRead, err)
}

// finish ends a settled follow at Until: it checks coverage of the whole
// followed interval, then drains the records appended up to now.
func (s *session) finish(ctx context.Context) error {
	if err := s.cov.CheckCoverage(ctx, s.q.Channels, s.req.Start, s.q.Until); err != nil {
		if !errors.Is(err, history.ErrIncomplete) {
			return fail(CauseRead, err)
		}
		s.sink.Warn(CauseCaptureGap, err)
		if !s.q.AllowPartial {
			return fail(CauseCaptureGap, err)
		}
	}
	high, err := s.r.HighWater(ctx)
	if err != nil {
		return fail(CauseRead, err)
	}
	for s.position < high {
		if ctx.Err() != nil {
			return nil
		}
		if done, err := s.page(ctx, high); done || err != nil {
			return err
		}
	}
	return nil
}
