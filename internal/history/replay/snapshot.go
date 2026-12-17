package replay

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// resolveStart fixes the snapshot: it requires live recorders for a
// follow, checks retention, takes the high-water mark and, for a fresh tail
// query, the per-channel tail starts. It returns when each tail began, by
// receive time.
func (s *session) resolveStart(ctx context.Context) (map[string]time.Time, error) {
	if s.req.Follow {
		if err := s.cov.Healthy(ctx, s.q.Channels, s.req.Start); err != nil {
			return nil, failIncompleteOrRead(err)
		}
	}
	if err := s.cov.CheckRetention(ctx, s.q); err != nil {
		if err = s.tolerate(err); err != nil {
			return nil, err
		}
	}
	end, err := s.r.HighWater(ctx)
	if err != nil {
		return nil, fail(CauseRead, err)
	}
	s.end = end
	if !s.req.Resumed && s.req.FromEnd {
		s.position = end
	}
	if s.q.Last <= 0 || s.req.Resumed {
		return nil, nil
	}
	selection, err := s.r.TailBoundary(ctx, s.q)
	if err != nil {
		return nil, failIncompleteOrRead(err)
	}
	s.end = selection.HighWater
	s.q.ChannelStarts = selection.Starts
	for _, warning := range selection.Warnings {
		s.sink.Warn(CauseIncomplete, warning)
	}
	return selection.Received, nil
}

// verifyCoverage checks that recorders covered each channel over the
// replayed interval, unless a fresh replay starts at the end.
func (s *session) verifyCoverage(ctx context.Context, tailReceived map[string]time.Time) error {
	if !s.req.FromEnd || s.req.Resumed {
		starts, err := s.cov.CoverageStarts(ctx, s.q.Channels, s.position)
		if err != nil {
			if err = s.tolerate(err); err != nil {
				return err
			}
		}
		for _, channel := range slices.Sorted(maps.Keys(starts)) {
			bound := starts[channel]
			if received, ok := tailReceived[channel]; ok {
				bound = received
			} else if !s.q.Since.IsZero() {
				bound = s.q.Since
			}
			start, end := s.coverageWindow(bound)
			if err = s.cov.CheckCoverage(ctx, []string{channel}, start, end); err != nil {
				if err = s.tolerate(err); err != nil {
					return err
				}
			}
		}
	}
	if s.q.TimeField == history.TimeEvent && !s.q.Since.IsZero() {
		s.sink.Warn(CauseEventTime, errEventTime)
	}
	return nil
}

// coverageWindow is the interval a channel whose replay starts at bound
// must be covered over: to Until, or to the run's start when there is no
// Until or a follow covers the rest.
func (s *session) coverageWindow(bound time.Time) (time.Time, time.Time) {
	end := s.q.Until
	if end.IsZero() || (s.req.Follow && end.After(s.req.Start)) {
		end = s.req.Start
	}
	if s.req.Follow && bound.After(s.req.Start) {
		bound = s.req.Start
	}
	return bound, end
}

// snapshot replays every record up to the snapshot's end. done reports
// that the replay ended inside it.
func (s *session) snapshot(ctx context.Context) (done bool, err error) {
	s.q.Last = 0
	for s.position < s.end {
		if ctx.Err() != nil {
			return true, nil
		}
		if done, err = s.page(ctx, s.end); done || err != nil {
			return true, err
		}
	}
	return false, s.checkpoint(s.position)
}

// page reads and emits one page up to high, then checkpoints its scan
// position. done reports that the replay ended.
func (s *session) page(ctx context.Context, high int64) (done bool, err error) {
	records, next, err := s.r.ReadThrough(ctx, s.q, s.position, high, pageSize)
	if err != nil {
		return true, fail(CauseRead, err)
	}
	if done, err = s.emit(ctx, records); done || err != nil {
		return true, err
	}
	s.position = next
	if err = s.checkpoint(next); err != nil {
		return true, err
	}
	return false, nil
}

// emit refreshes each record under the current moderation state and
// delivers the visible ones; a hidden record is only checkpointed. done
// reports that the replay ended.
func (s *session) emit(ctx context.Context, records []history.StoredRecord) (done bool, err error) {
	for _, r := range records {
		if ctx.Err() != nil {
			return true, nil
		}
		current, visible, err := s.r.Refresh(ctx, r, s.q.AllEvents)
		if err != nil {
			return true, failCursorOrRead(err)
		}
		if !visible {
			if err = s.checkpoint(r.Seq); err != nil {
				return true, err
			}
			continue
		}
		if done, err = s.deliver(ctx, current); done || err != nil {
			return true, err
		}
	}
	return false, nil
}

// deliver hands r to the sink and checkpoints it. done reports that the
// sink stopped or the Count is reached.
func (s *session) deliver(ctx context.Context, r history.StoredRecord) (done bool, err error) {
	stop, err := s.sink.Deliver(ctx, r)
	if err != nil {
		return true, fail(CauseDeliver, err)
	}
	if stop {
		return true, nil
	}
	s.delivered++
	s.lastOutput = s.clock()
	if err = s.checkpoint(r.Seq); err != nil {
		return true, err
	}
	return s.req.Count > 0 && s.delivered >= s.req.Count, nil
}

func (s *session) checkpoint(seq int64) error {
	if err := s.sink.Checkpoint(seq); err != nil {
		return fail(CauseCheckpoint, err)
	}
	return nil
}
