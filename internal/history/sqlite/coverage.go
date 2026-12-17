package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

func (s *Store) BeginCapture(ctx context.Context, channel, session string, transport automation.Transport, at time.Time) error {
	return execWrite(ctx, s, "INSERT INTO capture_intervals(channel,session,transport,started,heartbeat) VALUES(?,?,?,?,?)", channel, session, string(transport), at.UnixNano(), at.UnixNano())
}
func (s *Store) Heartbeat(ctx context.Context, session string, at time.Time) error {
	return execWrite(ctx, s, "UPDATE capture_intervals SET heartbeat=? WHERE session=? AND ended IS NULL", at.UnixNano(), session)
}
func (s *Store) EndCapture(ctx context.Context, session string, at time.Time, clean bool) error {
	return execWrite(ctx, s, "UPDATE capture_intervals SET ended=?,heartbeat=?,clean=? WHERE session=? AND ended IS NULL", at.UnixNano(), at.UnixNano(), clean, session)
}
func (s *Store) AddGap(ctx context.Context, g history.Gap) error {
	return execWrite(ctx, s, "INSERT INTO capture_gaps(channel,started,ended,cause,lost) VALUES(?,?,?,?,?)", g.Channel, g.Start.UnixNano(), g.End.UnixNano(), g.Cause, g.Lost)
}
func (s *Store) Healthy(ctx context.Context, channels []string, at time.Time) error {
	db, e := requireOpen(s)
	if e != nil {
		return e
	}
	for _, channel := range channels {
		var n int
		if e := db.QueryRowContext(ctx, "SELECT count(*) FROM capture_intervals WHERE channel=? AND ended IS NULL AND heartbeat>=?", channel, at.Add(-history.HeartbeatFreshness).UnixNano()).Scan(&n); e != nil {
			return e
		}
		if n == 0 {
			return fmt.Errorf("%w: no healthy recorder for #%s", history.ErrIncomplete, channel)
		}
	}
	return nil
}

type coverageWindow struct {
	start, end, now time.Time
}

func (s *Store) CheckCoverage(ctx context.Context, channels []string, start, end time.Time) error {
	db, e := requireOpen(s)
	if e != nil {
		return e
	}
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	return checkCoverage(ctx, tx, channels, coverageWindow{start: start, end: end, now: storeNow(s)})
}

func checkCoverage(ctx context.Context, q sqlQuerier, channels []string, w coverageWindow) error {
	if w.end.Before(w.start) {
		return fmt.Errorf("%w: invalid coverage interval", history.ErrIncomplete)
	}
	for _, channel := range channels {
		if e := checkChannelCoverage(ctx, q, channel, w); e != nil {
			return e
		}
	}
	return nil
}

func checkChannelCoverage(ctx context.Context, q sqlQuerier, channel string, w coverageWindow) error {
	position, covered, e := coveredThrough(ctx, q, channel, w)
	if e != nil {
		return e
	}
	if !covered || position.Before(w.end) {
		return fmt.Errorf("%w: uncovered interval for #%s", history.ErrIncomplete, channel)
	}
	gapSQL := "SELECT cause FROM capture_gaps WHERE channel=? AND started<? AND ended>? LIMIT 1"
	if w.start.Equal(w.end) {
		gapSQL = "SELECT cause FROM capture_gaps WHERE channel=? AND started<=? AND ended>? LIMIT 1"
	}
	var cause string
	e = q.QueryRowContext(ctx, gapSQL, channel, w.end.UnixNano(), w.start.UnixNano()).Scan(&cause)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if e == nil {
		return fmt.Errorf("%w: capture gap for #%s (%s)", history.ErrIncomplete, channel, cause)
	}
	return nil
}

func coveredThrough(ctx context.Context, q sqlQuerier, channel string, w coverageWindow) (time.Time, bool, error) {
	rows, e := q.QueryContext(ctx, "SELECT started,ended,heartbeat FROM capture_intervals WHERE channel=? AND started<=? ORDER BY started", channel, w.end.UnixNano())
	if e != nil {
		return time.Time{}, false, e
	}
	defer rows.Close()
	position := w.start
	covered := false
	for rows.Next() {
		var begin, beat int64
		var finish sql.NullInt64
		if e = rows.Scan(&begin, &finish, &beat); e != nil {
			return time.Time{}, false, e
		}
		last := fromNanos(beat)
		if finish.Valid {
			last = fromNanos(finish.Int64)
		} else if w.now.Sub(last) <= history.HeartbeatFreshness && w.now.After(last) {
			last = w.now
		}
		if fromNanos(begin).After(position) || last.Before(position) {
			continue
		}
		covered = true
		if last.After(position) {
			position = last
		}
	}
	if e = rows.Err(); e != nil {
		return time.Time{}, false, e
	}
	return position, covered, nil
}

// CoverageStarts finds the observation boundary each selected channel must cover.
// Quiet channels use capture start rather than requiring a chat message.
func (s *Store) CoverageStarts(ctx context.Context, channels []string, after int64) (map[string]time.Time, error) {
	db, e := requireOpen(s)
	if e != nil {
		return nil, e
	}
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	out := make(map[string]time.Time, len(channels))
	var resume sql.NullInt64
	if after > 0 {
		if e := tx.QueryRowContext(ctx, "SELECT received_at FROM events WHERE seq<=? ORDER BY seq DESC LIMIT 1", after).Scan(&resume); e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
	}
	var missing []error
	for _, channel := range channels {
		n := resume
		if !n.Valid {
			if e := tx.QueryRowContext(ctx, "SELECT MIN(received_at) FROM events WHERE channel=? AND seq>?", channel, after).Scan(&n); e != nil {
				return nil, e
			}
		}
		if !n.Valid {
			if e := tx.QueryRowContext(ctx, "SELECT MIN(started) FROM capture_intervals WHERE channel=?", channel).Scan(&n); e != nil {
				return nil, e
			}
		}
		if !n.Valid {
			missing = append(missing, fmt.Errorf("%w: #%s was never recorded", history.ErrIncomplete, channel))
			continue
		}
		out[channel] = fromNanos(n.Int64)
	}
	return out, errors.Join(missing...)
}

// CheckRetention distinguishes pruned content from known capture coverage.
func (s *Store) CheckRetention(ctx context.Context, q history.Query) error {
	db, e := requireOpen(s)
	if e != nil {
		return e
	}
	if e := q.Validate(); e != nil || q.Since.IsZero() {
		return e
	}
	field, e := q.TimeField.Column()
	if e != nil {
		return e
	}
	if len(q.Channels) == 0 {
		var channel string
		e := db.QueryRowContext(ctx, "SELECT channel FROM retention_state WHERE "+field+">=? ORDER BY channel LIMIT 1", q.Since.UnixNano()).Scan(&channel)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		return fmt.Errorf("%w: requested time includes pruned content for #%s", history.ErrIncomplete, channel)
	}
	for _, channel := range q.Channels {
		var bound int64
		e := db.QueryRowContext(ctx, "SELECT "+field+" FROM retention_state WHERE channel=?", channel).Scan(&bound)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil {
			return e
		}
		if q.Since.UnixNano() <= bound {
			return fmt.Errorf("%w: requested time includes pruned content for #%s", history.ErrIncomplete, channel)
		}
	}
	return nil
}

// EndChannelCapture closes only one channel's intervals for a writer session.
func (s *Store) EndChannelCapture(ctx context.Context, channel, session string, at time.Time, clean bool) error {
	return execWrite(ctx, s, "UPDATE capture_intervals SET ended=?,heartbeat=?,clean=? WHERE channel=? AND session=? AND ended IS NULL", at.UnixNano(), at.UnixNano(), clean, channel, session)
}
