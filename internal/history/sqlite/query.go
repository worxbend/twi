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

// rowBound is the most rows the page can return: seq is unique, so at most
// high-after rows lie in (after, high], and never more than a positive limit
// or history.MaxPageSize.
func (p readPage) rowBound() int {
	bound := min(max(p.high-p.after, 0), history.MaxPageSize)
	if p.limit > 0 {
		bound = min(bound, int64(p.limit))
	}
	return int(bound)
}

// ReadAfter is ReadThrough up to the high-water mark read at the call. A
// limit of 0 reads to that mark in one page.
func (s *Store) ReadAfter(ctx context.Context, q history.Query, after int64, limit int) ([]history.StoredRecord, int64, error) {
	high, err := s.HighWater(ctx)
	if err != nil {
		return nil, after, err
	}
	return read(ctx, s, q, readPage{after: after, high: high, limit: limit})
}

func read(ctx context.Context, s *Store, q history.Query, page readPage) ([]history.StoredRecord, int64, error) {
	db, err := requireOpen(s)
	if err != nil {
		return nil, page.after, err
	}
	if err := q.Validate(); err != nil {
		return nil, page.after, err
	}
	field, err := q.TimeField.Column()
	if err != nil {
		return nil, page.after, err
	}
	query, args := buildReadQuery(s.schema, q, field, page)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, page.after, err
	}
	defer rows.Close()
	result, err := decodeEvents(rows, s.uuid, page.rowBound())
	if err != nil {
		return nil, page.after, err
	}
	scan := max(page.after, page.high)
	if page.limit > 0 && len(result) == page.limit {
		scan = result[len(result)-1].Seq
	}
	return result, scan, nil
}

func buildReadQuery(schema int, q history.Query, field string, page readPage) (string, []any) {
	where := []string{"seq>?", "seq<=?"}
	args := []any{lowerBound(q, page.after), page.high}
	if len(q.Channels) > 0 {
		channels, channelArgs := inList("channel", q.Channels)
		where = append(where, channels)
		args = append(args, channelArgs...)
	}
	if len(q.ChannelStarts) > 0 {
		ranges := make([]string, 0, len(q.Channels))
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

// lowerBound is the seq a read may start after: after, raised to just before
// the earliest of q's ChannelStarts. No row below a channel's start is
// selected, so the raise changes no result, but SQLite then seeks to that
// earliest start instead of walking each channel's event_channel_seq entries
// from after, which for a fresh tail is seq 0. With several channels each is
// walked from that earliest start, not its own, so one quiet channel whose
// tail starts early makes the others read from there too. A channel without
// a start bounds nothing. The page's scan position still comes from after.
func lowerBound(q history.Query, after int64) int64 {
	if len(q.ChannelStarts) == 0 || len(q.Channels) == 0 {
		return after
	}
	first := q.ChannelStarts[q.Channels[0]]
	for _, channel := range q.Channels[1:] {
		first = min(first, q.ChannelStarts[channel])
	}
	return max(after, first-1)
}

// ReadThrough returns one bounded page within a previously captured high-water mark.
// The completed scan position advances over filtered rows, including empty pages.
func (s *Store) ReadThrough(ctx context.Context, q history.Query, after, high int64, limit int) ([]history.StoredRecord, int64, error) {
	if _, err := requireOpen(s); err != nil {
		return nil, after, err
	}
	if limit <= 0 || limit > history.MaxPageSize {
		return nil, after, fmt.Errorf("page size must be between 1 and %d", history.MaxPageSize)
	}
	return read(ctx, s, q, readPage{after: after, high: high, limit: limit})
}

// Refresh enforces current moderation state before a buffered record is emitted.
// A cancelled ctx fails it first. The lookup itself reads one row by primary
// key, so it runs without ctx's cancellation: under a cancellable ctx,
// database/sql and the driver each start a goroutine per query to watch ctx,
// which made every refresh about a third slower.
func (s *Store) Refresh(ctx context.Context, r history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return r, false, err
	}
	stmt, err := refreshStatement(ctx, s)
	if err != nil {
		return r, false, err
	}
	stored := storedEvent{seq: r.Seq}
	err = stmt.QueryRowContext(context.WithoutCancel(ctx), r.Seq).Scan(&stored.payload, &stored.deleted, &stored.replyDeleted)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, fmt.Errorf("%w: record no longer stored", history.ErrCursorExpired)
	}
	if err != nil {
		return r, false, err
	}
	current, err := stored.decode(s.uuid)
	if err != nil {
		return r, false, err
	}
	return current, all || !stored.deleted, nil
}

// TailBoundary finds the Nth most recent retained, visible message using the
// channel/sequence index. Its Go memory grows only with selected channel count.
func (s *Store) TailBoundary(ctx context.Context, q history.Query) (history.TailSelection, error) {
	out := history.TailSelection{Starts: map[string]int64{}, Received: map[string]time.Time{}, Counts: map[string]int64{}}
	db, err := requireOpen(s)
	if err != nil {
		return out, err
	}
	if q.Last <= 0 || len(q.Channels) == 0 {
		return out, fmt.Errorf("tail requires positive count and explicit channels")
	}
	if err := q.Validate(); err != nil {
		return out, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	high, err := highWater(ctx, tx)
	if err != nil {
		return out, err
	}
	out.HighWater = high
	p := tailParams{query: q, high: high, visible: visibleMessageSQL(s.schema), now: storeNow(s)}
	for _, channel := range q.Channels {
		if err = tailChannelBoundary(ctx, tx, channel, p, &out); err != nil {
			return out, err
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
	err := db.QueryRowContext(ctx, "SELECT seq,received_at FROM events e WHERE channel=? AND seq<=? AND "+p.visible+" ORDER BY seq DESC LIMIT 1 OFFSET ?", channel, p.high, p.query.Last-1).Scan(&seq, &received)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if errors.Is(err, sql.ErrNoRows) {
		var count int64
		if err = db.QueryRowContext(ctx, "SELECT count(*) FROM events e WHERE channel=? AND seq<=? AND "+p.visible, channel, p.high).Scan(&count); err != nil {
			return err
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
		if err = db.QueryRowContext(ctx, "SELECT seq,received_at FROM events e WHERE channel=? AND seq<=? AND "+p.visible+" ORDER BY seq LIMIT 1", channel, p.high).Scan(&seq, &received); err != nil {
			return err
		}
	} else {
		out.Counts[channel] = int64(p.query.Last)
	}
	out.Starts[channel] = seq
	var minReceived sql.NullInt64
	if err = db.QueryRowContext(ctx, "SELECT MIN(received_at) FROM events e WHERE channel=? AND seq>=? AND seq<=? AND "+p.visible, channel, seq, p.high).Scan(&minReceived); err != nil {
		return err
	}
	if minReceived.Valid {
		received = minReceived.Int64
	}
	out.Received[channel] = fromNanos(received)
	end := p.query.Until
	if end.IsZero() {
		end = p.now
	}
	if err = checkCoverage(ctx, db, []string{channel}, coverageWindow{start: out.Received[channel], end: end, now: p.now}); err != nil {
		if !p.query.AllowPartial || !errors.Is(err, history.ErrIncomplete) {
			return err
		}
		out.Warnings = append(out.Warnings, err)
	}
	return nil
}
