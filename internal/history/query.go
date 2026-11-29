package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/automation"
	"strings"
	"time"
)

// TimeField selects the time a Query's Since and Until bound.
type TimeField uint8

const (
	// TimeEvent bounds the time the event happened; it is the zero value.
	TimeEvent TimeField = iota
	// TimeReceived bounds the time the recorder received the event.
	TimeReceived
)

// ParseTimeField reads a --time-field value: "event" or "received".
func ParseTimeField(name string) (TimeField, error) {
	switch name {
	case "event":
		return TimeEvent, nil
	case "received":
		return TimeReceived, nil
	}
	return TimeEvent, errors.New("time field must be event or received")
}

// column is the events and retention_state column that holds the field.
func (f TimeField) column() (string, error) {
	switch f {
	case TimeEvent:
		return "event_at", nil
	case TimeReceived:
		return "received_at", nil
	}
	return "", errors.New("invalid time field")
}

// Validate rejects a selection no store can answer: an unknown TimeField,
// ChannelStarts without the Channels they start, a negative Last, or Until
// before Since. read, TailBoundary and CheckRetention call it first.
func (q Query) Validate() error {
	if _, err := q.TimeField.column(); err != nil {
		return err
	}
	if len(q.ChannelStarts) > 0 && len(q.Channels) == 0 {
		return errors.New("channel starts require explicit channels")
	}
	if q.Last < 0 {
		return errors.New("last must not be negative")
	}
	if !q.Until.IsZero() && q.Until.Before(q.Since) {
		return errors.New("until must not be before since")
	}
	return nil
}

func (s *Store) ReadAfter(ctx context.Context, q Query, after int64, limit int) ([]automation.Record, int64, error) {
	high, e := s.HighWater(ctx)
	if e != nil {
		return nil, after, e
	}
	return s.read(ctx, q, after, high, limit)
}
func (s *Store) read(ctx context.Context, q Query, after, high int64, limit int) ([]automation.Record, int64, error) {
	if e := q.Validate(); e != nil {
		return nil, after, e
	}
	field, e := q.TimeField.column()
	if e != nil {
		return nil, after, e
	}
	where := []string{"seq>?", "seq<=?"}
	args := []any{after, high}
	if len(q.Channels) > 0 {
		channels, channelArgs := inList("channel", q.Channels)
		where = append(where, channels)
		args = append(args, channelArgs...)
	}
	if len(q.ChannelStarts) > 0 {
		var ranges []string
		for _, channel := range q.Channels {
			ranges = append(ranges, "(channel=? AND seq>=?)")
			args = append(args, channel, q.ChannelStarts[channel])
		}
		where = append(where, "("+strings.Join(ranges, " OR ")+")")
	}
	if !q.AllEvents {
		where = append(where, s.visibleMessageSQL())
	}
	if !q.Since.IsZero() {
		where = append(where, field+">=?")
		args = append(args, q.Since.UnixNano())
	}
	if !q.Until.IsZero() {
		where = append(where, field+"<?")
		args = append(args, q.Until.UnixNano())
	}
	query := "SELECT " + s.protectedPayloadColumns() + " FROM events e WHERE " + strings.Join(where, " AND ") + " ORDER BY seq"
	if q.Last > 0 {
		where = append(where, s.visibleMessageSQL())
		query = "SELECT seq,payload,deleted,reply_deleted FROM (SELECT " + s.protectedPayloadColumns() + ",row_number() OVER (PARTITION BY channel ORDER BY seq DESC) AS rank FROM events e WHERE " + strings.Join(where, " AND ") + ") WHERE rank<=? ORDER BY seq"
		args = append(args, q.Last)
	}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, e := s.db.QueryContext(ctx, query, args...)
	if e != nil {
		return nil, after, e
	}
	defer rows.Close()
	result, e := decodeEvents(rows, s.uuid)
	if e != nil {
		return nil, after, e
	}
	scan := high
	if limit > 0 && len(result) == limit {
		scan = result[len(result)-1].Sequence
	}
	return result, scan, nil
}

// ReadThrough returns one bounded page within a previously captured high-water mark.
// The completed scan position advances over filtered rows, including empty pages.
func (s *Store) ReadThrough(ctx context.Context, q Query, after, high int64, limit int) ([]automation.Record, int64, error) {
	if limit <= 0 || limit > maxPageSize {
		return nil, after, fmt.Errorf("page size must be between 1 and %d", maxPageSize)
	}
	return s.read(ctx, q, after, high, limit)
}

// Refresh enforces current moderation state before a buffered record is emitted.
func (s *Store) Refresh(ctx context.Context, r automation.Record, all bool) (automation.Record, bool, error) {
	stored := storedEvent{seq: r.Sequence}
	columns := "e.payload,e.deleted,0"
	if s.schema < schemaRedactionPersisted {
		columns = "e.payload," + effectiveDeletedSQL(eventAlias) + "," + replyRedactionSQL()
	}
	e := s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM events e WHERE seq=?", r.Sequence).Scan(&stored.payload, &stored.deleted, &stored.replyDeleted)
	if e == sql.ErrNoRows {
		return r, false, ErrCursorExpired
	}
	if e != nil {
		return r, false, e
	}
	current, e := stored.decode(s.uuid)
	if e != nil {
		return r, false, e
	}
	return current, all || !stored.deleted, nil
}

// TailSelection describes a fixed snapshot's per-channel message boundary without
// loading payloads. Controls are selected later by the caller's AllEvents setting.
type TailSelection struct {
	HighWater int64
	Starts    map[string]int64
	Received  map[string]time.Time
	Counts    map[string]int64
	Warnings  []error
}

// TailBoundary finds the Nth most recent retained, visible message using the
// channel/sequence index. Its Go memory grows only with selected channel count.
func (s *Store) TailBoundary(ctx context.Context, q Query) (TailSelection, error) {
	out := TailSelection{Starts: map[string]int64{}, Received: map[string]time.Time{}, Counts: map[string]int64{}}
	if q.Last <= 0 || len(q.Channels) == 0 {
		return out, fmt.Errorf("tail requires positive count and explicit channels")
	}
	if e := q.Validate(); e != nil {
		return out, e
	}
	high, e := s.HighWater(ctx)
	if e != nil {
		return out, e
	}
	out.HighWater = high
	for _, channel := range q.Channels {
		var seq, received int64
		e = s.db.QueryRowContext(ctx, "SELECT seq,received_at FROM events e WHERE channel=? AND seq<=? AND "+s.visibleMessageSQL()+" ORDER BY seq DESC LIMIT 1 OFFSET ?", channel, high, q.Last-1).Scan(&seq, &received)
		if e != nil && e != sql.ErrNoRows {
			return out, e
		}
		if e == sql.ErrNoRows {
			var count int64
			if e = s.db.QueryRowContext(ctx, "SELECT count(*) FROM events e WHERE channel=? AND seq<=? AND "+s.visibleMessageSQL(), channel, high).Scan(&count); e != nil {
				return out, e
			}
			out.Counts[channel] = count
			warning := fmt.Errorf("%w: #%s has %d of %d requested messages", ErrIncomplete, channel, count, q.Last)
			if !q.AllowPartial {
				return out, warning
			}
			out.Warnings = append(out.Warnings, warning)
			if count == 0 {
				out.Starts[channel] = high + 1
				continue
			}
			if e = s.db.QueryRowContext(ctx, "SELECT seq,received_at FROM events e WHERE channel=? AND seq<=? AND "+s.visibleMessageSQL()+" ORDER BY seq LIMIT 1", channel, high).Scan(&seq, &received); e != nil {
				return out, e
			}
		} else {
			out.Counts[channel] = int64(q.Last)
		}
		out.Starts[channel] = seq
		if e = s.db.QueryRowContext(ctx, "SELECT MIN(received_at) FROM events e WHERE channel=? AND seq>=? AND seq<=? AND "+s.visibleMessageSQL(), channel, seq, high).Scan(&received); e != nil {
			return out, e
		}
		out.Received[channel] = fromNanos(received)
		end := q.Until
		if end.IsZero() {
			end = s.now()
		}
		if e = s.CheckCoverage(ctx, []string{channel}, out.Received[channel], end); e != nil {
			if !q.AllowPartial {
				return out, e
			}
			out.Warnings = append(out.Warnings, e)
		}
	}
	return out, nil
}
