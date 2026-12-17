package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/history"
)

type readPage struct {
	after, high int64
	limit       int
}

func (s *Store) ReadAfter(ctx context.Context, q history.Query, after int64, limit int) ([]history.StoredRecord, int64, error) {
	high, e := s.HighWater(ctx)
	if e != nil {
		return nil, after, e
	}
	return read(ctx, s, q, readPage{after: after, high: high, limit: limit})
}

func read(ctx context.Context, s *Store, q history.Query, page readPage) ([]history.StoredRecord, int64, error) {
	db, e := requireOpen(s)
	if e != nil {
		return nil, page.after, e
	}
	if e := q.Validate(); e != nil {
		return nil, page.after, e
	}
	field, e := q.TimeField.Column()
	if e != nil {
		return nil, page.after, e
	}
	query, args := buildReadQuery(s.schema, q, field, page)
	rows, e := db.QueryContext(ctx, query, args...)
	if e != nil {
		return nil, page.after, e
	}
	defer rows.Close()
	result, e := decodeEvents(rows, s.uuid)
	if e != nil {
		return nil, page.after, e
	}
	scan := max(page.after, page.high)
	if page.limit > 0 && len(result) == page.limit {
		scan = result[len(result)-1].Seq
	}
	return result, scan, nil
}

func buildReadQuery(schema int, q history.Query, field string, page readPage) (string, []any) {
	where := []string{"seq>?", "seq<=?"}
	args := []any{page.after, page.high}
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
	if !q.AllEvents || q.Last > 0 {
		where = append(where, visibleMessageSQL(schema))
	}
	if !q.Since.IsZero() {
		where = append(where, field+">=?")
		args = append(args, q.Since.UnixNano())
	}
	if !q.Until.IsZero() {
		where = append(where, field+"<?")
		args = append(args, q.Until.UnixNano())
	}
	cols := protectedPayloadColumns(schema)
	query := "SELECT " + cols + " FROM events e WHERE " + strings.Join(where, " AND ") + " ORDER BY seq"
	if q.Last > 0 {
		query = "SELECT seq,payload,deleted,reply_deleted FROM (SELECT " + cols + ",row_number() OVER (PARTITION BY channel ORDER BY seq DESC) AS rank FROM events e WHERE " + strings.Join(where, " AND ") + ") WHERE rank<=? ORDER BY seq"
		args = append(args, q.Last)
	}
	if page.limit > 0 {
		query += " LIMIT ?"
		args = append(args, page.limit)
	}
	return query, args
}

// ReadThrough returns one bounded page within a previously captured high-water mark.
// The completed scan position advances over filtered rows, including empty pages.
func (s *Store) ReadThrough(ctx context.Context, q history.Query, after, high int64, limit int) ([]history.StoredRecord, int64, error) {
	if _, e := requireOpen(s); e != nil {
		return nil, after, e
	}
	if limit <= 0 || limit > history.MaxPageSize {
		return nil, after, fmt.Errorf("page size must be between 1 and %d", history.MaxPageSize)
	}
	return read(ctx, s, q, readPage{after: after, high: high, limit: limit})
}

// Refresh enforces current moderation state before a buffered record is emitted.
func (s *Store) Refresh(ctx context.Context, r history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	db, e := requireOpen(s)
	if e != nil {
		return r, false, e
	}
	stored := storedEvent{seq: r.Seq}
	columns := "e.payload,e.deleted,0"
	if s.schema < schemaRedactionPersisted {
		columns = "e.payload," + effectiveDeletedSQL(eventAlias) + "," + replyRedactionSQL()
	}
	e = db.QueryRowContext(ctx, "SELECT "+columns+" FROM events e WHERE seq=?", r.Seq).Scan(&stored.payload, &stored.deleted, &stored.replyDeleted)
	if errors.Is(e, sql.ErrNoRows) {
		return r, false, history.ErrCursorExpired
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

// TailBoundary finds the Nth most recent retained, visible message using the
// channel/sequence index. Its Go memory grows only with selected channel count.
func (s *Store) TailBoundary(ctx context.Context, q history.Query) (history.TailSelection, error) {
	out := history.TailSelection{Starts: map[string]int64{}, Received: map[string]time.Time{}, Counts: map[string]int64{}}
	db, e := requireOpen(s)
	if e != nil {
		return out, e
	}
	if q.Last <= 0 || len(q.Channels) == 0 {
		return out, fmt.Errorf("tail requires positive count and explicit channels")
	}
	if e := q.Validate(); e != nil {
		return out, e
	}
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	high, e := highWater(ctx, tx)
	if e != nil {
		return out, e
	}
	out.HighWater = high
	p := tailParams{query: q, high: high, visible: visibleMessageSQL(s.schema), now: storeNow(s)}
	for _, channel := range q.Channels {
		if e = tailChannelBoundary(ctx, tx, channel, p, &out); e != nil {
			return out, e
		}
	}
	return out, nil
}

type tailParams struct {
	query   history.Query
	high    int64
	visible string
	now     time.Time
}

func tailChannelBoundary(ctx context.Context, db sqlQuerier, channel string, p tailParams, out *history.TailSelection) error {
	var seq, received int64
	e := db.QueryRowContext(ctx, "SELECT seq,received_at FROM events e WHERE channel=? AND seq<=? AND "+p.visible+" ORDER BY seq DESC LIMIT 1 OFFSET ?", channel, p.high, p.query.Last-1).Scan(&seq, &received)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if errors.Is(e, sql.ErrNoRows) {
		var count int64
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM events e WHERE channel=? AND seq<=? AND "+p.visible, channel, p.high).Scan(&count); e != nil {
			return e
		}
		out.Counts[channel] = count
		warning := fmt.Errorf("%w: #%s has %d of %d requested messages", history.ErrIncomplete, channel, count, p.query.Last)
		if !p.query.AllowPartial {
			return warning
		}
		out.Warnings = append(out.Warnings, warning)
		if count == 0 {
			out.Starts[channel] = p.high + 1
			return nil
		}
		if e = db.QueryRowContext(ctx, "SELECT seq,received_at FROM events e WHERE channel=? AND seq<=? AND "+p.visible+" ORDER BY seq LIMIT 1", channel, p.high).Scan(&seq, &received); e != nil {
			return e
		}
	} else {
		out.Counts[channel] = int64(p.query.Last)
	}
	out.Starts[channel] = seq
	var minReceived sql.NullInt64
	if e = db.QueryRowContext(ctx, "SELECT MIN(received_at) FROM events e WHERE channel=? AND seq>=? AND seq<=? AND "+p.visible, channel, seq, p.high).Scan(&minReceived); e != nil {
		return e
	}
	if minReceived.Valid {
		received = minReceived.Int64
	}
	out.Received[channel] = fromNanos(received)
	end := p.query.Until
	if end.IsZero() {
		end = p.now
	}
	if e = checkCoverage(ctx, db, []string{channel}, coverageWindow{start: out.Received[channel], end: end, now: p.now}); e != nil {
		if !p.query.AllowPartial || !errors.Is(e, history.ErrIncomplete) {
			return e
		}
		out.Warnings = append(out.Warnings, e)
	}
	return nil
}
