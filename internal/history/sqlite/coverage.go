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

// BeginCapture opens a capture interval of session for channel at at. It,
// Heartbeat, EndCapture and AddGap are writes: a reader Store returns
// history.ErrReadOnly and a full disk history.ErrStorageFull.
func (s *Store) BeginCapture(ctx context.Context, channel, session string, transport automation.Transport, at time.Time) error {
	return execWrite(ctx, s, "INSERT INTO capture_intervals(channel,session,transport,started,heartbeat) VALUES(?,?,?,?,?)", channel, session, string(transport), at.UnixNano(), at.UnixNano())
}

// Heartbeat marks every open interval of session alive at at.
func (s *Store) Heartbeat(ctx context.Context, session string, at time.Time) error {
	return execWrite(ctx, s, "UPDATE capture_intervals SET heartbeat=? WHERE session=? AND ended IS NULL", at.UnixNano(), session)
}

// EndCapture closes every open interval of session at at; clean marks an
// orderly stop.
func (s *Store) EndCapture(ctx context.Context, session string, at time.Time, clean bool) error {
	return execWrite(ctx, s, "UPDATE capture_intervals SET ended=?,heartbeat=?,clean=? WHERE session=? AND ended IS NULL", at.UnixNano(), at.UnixNano(), clean, session)
}

// AddGap records a span in which the recorder lost events for g.Channel.
func (s *Store) AddGap(ctx context.Context, g history.Gap) error {
	return execWrite(ctx, s, "INSERT INTO capture_gaps(channel,started,ended,cause,lost) VALUES(?,?,?,?,?)", g.Channel, g.Start.UnixNano(), g.End.UnixNano(), g.Cause, g.Lost)
}

// Healthy reports history.ErrIncomplete unless every channel has an open
// capture interval with a heartbeat fresh at at.
func (s *Store) Healthy(ctx context.Context, channels []string, at time.Time) error {
	db, err := requireOpen(s)
	if err != nil {
		return err
	}
	for _, channel := range channels {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM capture_intervals WHERE channel=? AND ended IS NULL AND heartbeat>=?", channel, at.Add(-history.HeartbeatFreshness).UnixNano()).Scan(&n); err != nil {
			return err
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

// CheckCoverage reports history.ErrIncomplete unless capture intervals
// cover every channel from start to end without a gap. It reads in one
// read-only transaction.
func (s *Store) CheckCoverage(ctx context.Context, channels []string, start, end time.Time) error {
	db, err := requireOpen(s)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return checkCoverage(ctx, tx, channels, coverageWindow{start: start, end: end, now: storeNow(s)})
}

func checkCoverage(ctx context.Context, q sqlQuerier, channels []string, w coverageWindow) error {
	if w.end.Before(w.start) {
		return fmt.Errorf("%w: invalid coverage interval", history.ErrIncomplete)
	}
	for _, channel := range channels {
		if err := checkChannelCoverage(ctx, q, channel, w); err != nil {
			return err
		}
	}
	return nil
}

func checkChannelCoverage(ctx context.Context, q sqlQuerier, channel string, w coverageWindow) error {
	position, covered, err := coveredThrough(ctx, q, channel, w)
	if err != nil {
		return err
	}
	if !covered || position.Before(w.end) {
		return fmt.Errorf("%w: uncovered interval for #%s", history.ErrIncomplete, channel)
	}
	gapSQL := "SELECT cause FROM capture_gaps WHERE channel=? AND started<? AND ended>? LIMIT 1"
	if w.start.Equal(w.end) {
		gapSQL = "SELECT cause FROM capture_gaps WHERE channel=? AND started<=? AND ended>? LIMIT 1"
	}
	var cause string
	err = q.QueryRowContext(ctx, gapSQL, channel, w.end.UnixNano(), w.start.UnixNano()).Scan(&cause)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		return fmt.Errorf("%w: capture gap for #%s (%s)", history.ErrIncomplete, channel, cause)
	}
	return nil
}

func coveredThrough(ctx context.Context, q sqlQuerier, channel string, w coverageWindow) (time.Time, bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT started,ended,heartbeat FROM capture_intervals WHERE channel=? AND started<=? ORDER BY started", channel, w.end.UnixNano())
	if err != nil {
		return time.Time{}, false, err
	}
	defer rows.Close()
	position := w.start
	covered := false
	for rows.Next() {
		var begin, beat int64
		var finish sql.NullInt64
		if err = rows.Scan(&begin, &finish, &beat); err != nil {
			return time.Time{}, false, err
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
	if err = rows.Err(); err != nil {
		return time.Time{}, false, err
	}
	return position, covered, nil
}

// CoverageStarts finds the observation boundary each selected channel must cover.
// Quiet channels use capture start rather than requiring a chat message.
func (s *Store) CoverageStarts(ctx context.Context, channels []string, after int64) (map[string]time.Time, error) {
	db, err := requireOpen(s)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := make(map[string]time.Time, len(channels))
	var resume sql.NullInt64
	if after > 0 {
		if err := tx.QueryRowContext(ctx, "SELECT received_at FROM events WHERE seq<=? ORDER BY seq DESC LIMIT 1", after).Scan(&resume); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	var missing []error
	for _, channel := range channels {
		n := resume
		if !n.Valid {
			if err := tx.QueryRowContext(ctx, "SELECT MIN(received_at) FROM events WHERE channel=? AND seq>?", channel, after).Scan(&n); err != nil {
				return nil, err
			}
		}
		if !n.Valid {
			if err := tx.QueryRowContext(ctx, "SELECT MIN(started) FROM capture_intervals WHERE channel=?", channel).Scan(&n); err != nil {
				return nil, err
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
	db, err := requireOpen(s)
	if err != nil {
		return err
	}
	if err := q.Validate(); err != nil || q.Since.IsZero() {
		return err
	}
	field, err := q.TimeField.Column()
	if err != nil {
		return err
	}
	if len(q.Channels) == 0 {
		var channel string
		err := db.QueryRowContext(ctx, "SELECT channel FROM retention_state WHERE "+field+">=? ORDER BY channel LIMIT 1", q.Since.UnixNano()).Scan(&channel)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: requested time includes pruned content for #%s", history.ErrIncomplete, channel)
	}
	for _, channel := range q.Channels {
		var bound int64
		err := db.QueryRowContext(ctx, "SELECT "+field+" FROM retention_state WHERE channel=?", channel).Scan(&bound)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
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
