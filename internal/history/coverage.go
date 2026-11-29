package history

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// Gap is a span of one channel's chat that a recorder knows it missed.
type Gap struct {
	Channel string
	Start   time.Time
	End     time.Time
	Cause   string
	Lost    *int64
}

func (s *Store) BeginCapture(ctx context.Context, channel, session string, transport automation.Transport, at time.Time) error {
	if e := requireWriter(s); e != nil {
		return e
	}
	_, e := s.db.ExecContext(ctx, "INSERT INTO capture_intervals(channel,session,transport,started,heartbeat) VALUES(?,?,?,?,?)", channel, session, string(transport), at.UnixNano(), at.UnixNano())
	return e
}
func (s *Store) Heartbeat(ctx context.Context, session string, at time.Time) error {
	if e := requireWriter(s); e != nil {
		return e
	}
	_, e := s.db.ExecContext(ctx, "UPDATE capture_intervals SET heartbeat=? WHERE session=? AND ended IS NULL", at.UnixNano(), session)
	return e
}
func (s *Store) EndCapture(ctx context.Context, session string, at time.Time, clean bool) error {
	if e := requireWriter(s); e != nil {
		return e
	}
	_, e := s.db.ExecContext(ctx, "UPDATE capture_intervals SET ended=?,heartbeat=?,clean=? WHERE session=? AND ended IS NULL", at.UnixNano(), at.UnixNano(), clean, session)
	return e
}
func (s *Store) AddGap(ctx context.Context, g Gap) error {
	if e := requireWriter(s); e != nil {
		return e
	}
	_, e := s.db.ExecContext(ctx, "INSERT INTO capture_gaps(channel,started,ended,cause,lost) VALUES(?,?,?,?,?)", g.Channel, g.Start.UnixNano(), g.End.UnixNano(), g.Cause, g.Lost)
	return e
}
func (s *Store) Healthy(ctx context.Context, channels []string, at time.Time) error {
	for _, channel := range channels {
		var n int
		if e := s.db.QueryRowContext(ctx, "SELECT count(*) FROM capture_intervals WHERE channel=? AND ended IS NULL AND heartbeat>=?", channel, at.Add(-heartbeatFreshness).UnixNano()).Scan(&n); e != nil {
			return e
		}
		if n == 0 {
			return fmt.Errorf("%w: no healthy recorder for #%s", ErrIncomplete, channel)
		}
	}
	return nil
}
func (s *Store) CheckCoverage(ctx context.Context, channels []string, start, end time.Time) error {
	if end.Before(start) {
		return fmt.Errorf("%w: invalid coverage interval", ErrIncomplete)
	}
	now := s.now()
	for _, channel := range channels {
		rows, e := s.db.QueryContext(ctx, "SELECT started,ended,heartbeat FROM capture_intervals WHERE channel=? AND started<=? ORDER BY started", channel, end.UnixNano())
		if e != nil {
			return e
		}
		position := start
		for rows.Next() {
			var begin, beat int64
			var finish sql.NullInt64
			if e = rows.Scan(&begin, &finish, &beat); e != nil {
				rows.Close()
				return e
			}
			last := fromNanos(beat)
			if finish.Valid {
				last = fromNanos(finish.Int64)
			} else if now.Sub(last) <= heartbeatFreshness && now.After(last) {
				last = now
			}
			if fromNanos(begin).After(position) || last.Before(position) {
				continue
			}
			if last.After(position) {
				position = last
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if position.Before(end) {
			return fmt.Errorf("%w: uncovered interval for #%s", ErrIncomplete, channel)
		}
		var cause string
		e = s.db.QueryRowContext(ctx, "SELECT cause FROM capture_gaps WHERE channel=? AND started<? AND ended>? LIMIT 1", channel, end.UnixNano(), start.UnixNano()).Scan(&cause)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if e == nil {
			return fmt.Errorf("%w: capture gap for #%s (%s)", ErrIncomplete, channel, cause)
		}
	}
	return nil
}

// CoverageStarts finds the observation boundary each selected channel must cover.
// Quiet channels use capture start rather than requiring a chat message.
func (s *Store) CoverageStarts(ctx context.Context, channels []string, after int64) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	var resume sql.NullInt64
	if after > 0 {
		if e := s.db.QueryRowContext(ctx, "SELECT received_at FROM events WHERE seq<=? ORDER BY seq DESC LIMIT 1", after).Scan(&resume); e != nil && e != sql.ErrNoRows {
			return nil, e
		}
	}
	for _, channel := range channels {
		var n sql.NullInt64
		if e := s.db.QueryRowContext(ctx, "SELECT MIN(received_at) FROM events WHERE channel=? AND seq>?", channel, after).Scan(&n); e != nil {
			return nil, e
		}
		if resume.Valid {
			n = resume
		}
		if !n.Valid {
			if e := s.db.QueryRowContext(ctx, "SELECT MIN(started) FROM capture_intervals WHERE channel=?", channel).Scan(&n); e != nil {
				return nil, e
			}
		}
		if !n.Valid {
			return nil, fmt.Errorf("%w: #%s was never recorded", ErrIncomplete, channel)
		}
		out[channel] = fromNanos(n.Int64)
	}
	return out, nil
}

// CheckRetention distinguishes pruned content from known capture coverage.
func (s *Store) CheckRetention(ctx context.Context, q Query) error {
	if e := q.Validate(); e != nil || q.Since.IsZero() {
		return e
	}
	field, e := q.TimeField.column()
	if e != nil {
		return e
	}
	for _, channel := range q.Channels {
		var bound int64
		e := s.db.QueryRowContext(ctx, "SELECT "+field+" FROM retention_state WHERE channel=?", channel).Scan(&bound)
		if e == sql.ErrNoRows {
			continue
		}
		if e != nil {
			return e
		}
		if q.Since.UnixNano() <= bound {
			return fmt.Errorf("%w: requested time includes pruned content for #%s", ErrIncomplete, channel)
		}
	}
	return nil
}

// EndChannelCapture closes only one channel's intervals for a writer session.
func (s *Store) EndChannelCapture(ctx context.Context, channel, session string, at time.Time, clean bool) error {
	if e := requireWriter(s); e != nil {
		return e
	}
	_, err := s.db.ExecContext(ctx, "UPDATE capture_intervals SET ended=?,heartbeat=?,clean=? WHERE channel=? AND session=? AND ended IS NULL", at.UnixNano(), at.UnixNano(), clean, channel, session)
	return err
}
