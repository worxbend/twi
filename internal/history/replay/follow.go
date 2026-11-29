package replay

import (
	"context"
	"errors"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// follow polls for records appended after the snapshot until ctx ends, the
// sink stops, Idle passes without a delivery, or Until is reached.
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
	if s.req.Idle > 0 && s.now().Sub(s.lastOutput) >= s.req.Idle {
		return true, nil
	}
	if !s.q.Until.IsZero() && !s.now().Before(s.q.Until) {
		return true, s.finish(ctx)
	}
	if err = s.r.ValidatePosition(ctx, s.position); err != nil {
		return true, fail(CauseCursor, err)
	}
	if err = s.checkCapture(ctx); err != nil {
		return true, err
	}
	records, next, err := s.r.ReadAfter(ctx, s.q, s.position, pageSize)
	if err != nil {
		return true, fail(CauseRead, err)
	}
	s.position = next
	if done, err = s.emit(ctx, records); done || err != nil {
		return true, err
	}
	if err = s.checkpoint(s.position); err != nil {
		return true, err
	}
	return false, nil
}

// checkCapture warns once per distinct issue while a recorder is not live or
// coverage since the run's start has a gap, and stops the follow on one
// unless the query allows partial history.
func (s *session) checkCapture(ctx context.Context) error {
	healthErr := s.cov.Healthy(ctx, s.q.Channels, s.now())
	coverageErr := s.cov.CheckCoverage(ctx, s.q.Channels, s.req.Start, s.now())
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

// finish ends a follow at Until: it checks coverage of the whole followed
// interval, then drains the records appended up to now.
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
		if done, err := s.page(ctx, high); done || err != nil {
			return err
		}
	}
	return nil
}
