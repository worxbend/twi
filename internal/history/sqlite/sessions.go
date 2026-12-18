package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/worxbend/twi/internal/history"
)

// SessionReader is a Store as a history.SessionReader; Close is the Store's.
// Store itself has no Sessions method, which keeps it within its method
// budget.
type SessionReader struct{ *Store }

// Sessions lists q's recorder sessions, newest first. It reads the capture
// intervals in one statement, so one read snapshot.
func (r SessionReader) Sessions(ctx context.Context, q history.SessionQuery) ([]history.Session, error) {
	return listSessions(ctx, r.Store, q)
}

var _ history.SessionReader = SessionReader{}

func listSessions(ctx context.Context, s *Store, q history.SessionQuery) ([]history.Session, error) {
	db, err := requireOpen(s)
	if err != nil {
		return nil, err
	}
	if q.Limit < 1 || q.Limit > history.MaxSessions {
		return nil, fmt.Errorf("session limit must be between 1 and %d", history.MaxSessions)
	}
	query, args := sessionsQuery(s.schema, q)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSessions(rows, storeNow(s))
}

// sessionsQuery is listSessions' statement. picked groups the capture
// intervals by session and keeps the newest q.Limit sessions that captured
// one of q.Channels and were capturing at or after q.Since. Every interval of
// a picked session then follows, grouped by session and channel, with the
// visible messages its channel received within it and the channel's
// retention bound, the receive time of its newest pruned event.
func sessionsQuery(schema int, q history.SessionQuery) (string, []any) {
	var args []any
	picked := "SELECT session,MIN(started) AS first FROM capture_intervals"
	if len(q.Channels) > 0 {
		channels, channelArgs := inList("channel", q.Channels)
		picked += " WHERE session IN (SELECT session FROM capture_intervals WHERE " + channels + ")"
		args = append(args, channelArgs...)
	}
	picked += " GROUP BY session"
	if !q.Since.IsZero() {
		picked += " HAVING COUNT(ended)<COUNT(*) OR MAX(ended)>=?"
		args = append(args, q.Since.UnixNano())
	}
	picked += " ORDER BY first DESC,session DESC LIMIT ?"
	args = append(args, q.Limit)
	// An open interval's end is the largest int64, not an OR on c.ended IS
	// NULL, so both bounds of event_channel_received's range stay sargable
	// and each count reads only its interval's events.
	messages := "(SELECT count(*) FROM events e WHERE e.channel=c.channel AND e.received_at>=c.started AND e.received_at<COALESCE(c.ended,9223372036854775807) AND " + visibleMessageSQL(schema) + ")"
	bound := "(SELECT r.received_at FROM retention_state r WHERE r.channel=c.channel)"
	return "WITH picked AS (" + picked + ") SELECT c.session,p.first,c.transport,c.channel,c.started,c.ended,c.heartbeat,c.clean," + messages + "," + bound +
		" FROM picked p JOIN capture_intervals c ON c.session=p.session ORDER BY p.first DESC,p.session DESC,c.channel,c.started", args
}

// sessionRow is one row of sessionsQuery: an interval of a session's channel.
type sessionRow struct {
	session, transport, channel string
	first, started, heartbeat   int64
	ended, bound                sql.NullInt64
	clean                       bool
	messages                    int64
}

// scanSessions folds sessionsQuery's rows into sessions. A channel is
// partial when its first interval in the session starts at or before its
// retention bound. Health is judged at now.
func scanSessions(rows *sql.Rows, now time.Time) ([]history.Session, error) {
	var sessions []history.Session
	for rows.Next() {
		var r sessionRow
		if err := rows.Scan(&r.session, &r.first, &r.transport, &r.channel, &r.started, &r.ended, &r.heartbeat, &r.clean, &r.messages, &r.bound); err != nil {
			return nil, err
		}
		if len(sessions) == 0 || sessions[len(sessions)-1].ID != r.session {
			sessions = append(sessions, history.Session{ID: r.session, Transport: r.transport, Started: fromNanos(r.first), Clean: true})
		}
		s := &sessions[len(sessions)-1]
		if len(s.Channels) == 0 || s.Channels[len(s.Channels)-1].Channel != r.channel {
			s.Channels = append(s.Channels, history.SessionChannel{Channel: r.channel, Partial: r.bound.Valid && r.started <= r.bound.Int64})
		}
		c := &s.Channels[len(s.Channels)-1]
		interval := history.SessionInterval{Started: fromNanos(r.started), Clean: r.clean}
		if r.ended.Valid {
			interval.Ended = new(fromNanos(r.ended.Int64))
		} else if now.Sub(fromNanos(r.heartbeat)) <= history.HeartbeatFreshness {
			s.Healthy = true
		}
		c.Intervals = append(c.Intervals, interval)
		c.Messages += r.messages
		s.Clean = s.Clean && interval.Ended != nil && interval.Clean
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].Ended = sessionEnd(sessions[i])
	}
	return sessions, nil
}

// sessionEnd is the latest end of s's intervals, or nil while one is open.
func sessionEnd(s history.Session) *time.Time {
	var end *time.Time
	for _, c := range s.Channels {
		for _, interval := range c.Intervals {
			if interval.Ended == nil {
				return nil
			}
			if end == nil || interval.Ended.After(*end) {
				end = interval.Ended
			}
		}
	}
	return end
}
