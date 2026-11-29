// Package historytest provides an in-memory history store and the reader
// contract every history.Reader must meet. Production code must not import
// it (ADR 0011).
package historytest

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// maxBatch and maxPage are the SQLite store's AppendBatch and ReadThrough
// limits, so tests written against Memory fail the same way.
const (
	maxBatch = 100
	maxPage  = 1024
)

var (
	_ history.Reader = (*Memory)(nil)
	_ history.Writer = (*Memory)(nil)
)

// Memory is a history.Reader and history.Writer over records held in
// append order. Unlike the SQLite store it applies no moderation, identity
// dedupe or byte budget: Refresh hides a record only when it is marked
// Deleted, TailBoundary checks no capture coverage, and Prune removes by
// age alone.
type Memory struct {
	mu       sync.Mutex
	uuid     string
	records  []history.StoredRecord
	low      int64 // newest pruned sequence
	high     int64 // newest assigned sequence
	captures []history.Capture
	gaps     []history.Gap
}

// NewMemory returns an empty store with a fresh identity.
func NewMemory() *Memory {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	return &Memory{uuid: hex.EncodeToString(b)}
}

func (m *Memory) UUID() string { return m.uuid }
func (m *Memory) Close() error { return nil }

func (m *Memory) HighWater(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.high, nil
}

func (m *Memory) ValidatePosition(_ context.Context, seq int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if seq < 0 || (m.low > 0 && seq <= m.low) || seq > m.high {
		return history.ErrCursorExpired
	}
	return nil
}

// AppendBatch stores 1 to 100 records with the next sequences, as observed
// history records carrying their cursors.
func (m *Memory) AppendBatch(_ context.Context, records []automation.Record) ([]history.AppendResult, error) {
	if len(records) == 0 || len(records) > maxBatch {
		return nil, errors.New("history batch requires 1 to 100 records")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	results := make([]history.AppendResult, 0, len(records))
	for _, r := range records {
		m.high++
		r.Source = automation.SourceHistory
		cursor := history.Position{Store: m.uuid, Seq: m.high}.String()
		r.Cursor = &cursor
		stored := history.StoredRecord{Seq: m.high, Record: r}
		m.records = append(m.records, stored)
		results = append(results, history.AppendResult{StoredRecord: stored, Inserted: true})
	}
	return results, nil
}

func (m *Memory) ReadThrough(_ context.Context, q history.Query, after, high int64, limit int) ([]history.StoredRecord, int64, error) {
	if limit <= 0 || limit > maxPage {
		return nil, after, fmt.Errorf("page size must be between 1 and %d", maxPage)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read(q, after, high, limit)
}

func (m *Memory) ReadAfter(_ context.Context, q history.Query, after int64, limit int) ([]history.StoredRecord, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read(q, after, m.high, limit)
}

// read selects q's records with after < seq <= high, in sequence order, up
// to limit (0 is no limit). The scan position is high unless the page is
// full, so filtered rows still advance it.
func (m *Memory) read(q history.Query, after, high int64, limit int) ([]history.StoredRecord, int64, error) {
	if err := q.Validate(); err != nil {
		return nil, after, err
	}
	var out []history.StoredRecord
	for _, r := range m.records {
		if r.Seq > after && r.Seq <= high && selects(q, r) {
			out = append(out, r)
		}
	}
	if q.Last > 0 {
		out = lastPerChannel(out, q.Last)
	}
	if limit > 0 && len(out) >= limit {
		out = out[:limit]
		return out, out[limit-1].Seq, nil
	}
	return out, high, nil
}

func (m *Memory) Refresh(_ context.Context, r history.StoredRecord, all bool) (history.StoredRecord, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, found := slices.BinarySearchFunc(m.records, r.Seq, func(stored history.StoredRecord, seq int64) int {
		return cmp.Compare(stored.Seq, seq)
	})
	if !found {
		return r, false, history.ErrCursorExpired
	}
	current := m.records[i]
	return current, all || !current.Record.Deleted, nil
}

// TailBoundary finds where each channel's last q.Last visible messages
// start. A channel with fewer is ErrIncomplete, or a warning when q allows
// partial history.
func (m *Memory) TailBoundary(_ context.Context, q history.Query) (history.TailSelection, error) {
	out := history.TailSelection{Starts: map[string]int64{}, Received: map[string]time.Time{}, Counts: map[string]int64{}}
	if q.Last <= 0 || len(q.Channels) == 0 {
		return out, errors.New("tail requires positive count and explicit channels")
	}
	if err := q.Validate(); err != nil {
		return out, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out.HighWater = m.high
	for _, channel := range q.Channels {
		messages := m.visibleMessages(channel)
		count := min(len(messages), q.Last)
		out.Counts[channel] = int64(count)
		if count < q.Last {
			warning := fmt.Errorf("%w: #%s has %d of %d requested messages", history.ErrIncomplete, channel, count, q.Last)
			if !q.AllowPartial {
				return out, warning
			}
			out.Warnings = append(out.Warnings, warning)
		}
		if count == 0 {
			out.Starts[channel] = m.high + 1
			continue
		}
		tail := messages[len(messages)-count:]
		out.Starts[channel] = tail[0].Seq
		out.Received[channel] = earliestReceived(tail)
	}
	return out, nil
}

func (m *Memory) visibleMessages(channel string) []history.StoredRecord {
	var out []history.StoredRecord
	for _, r := range m.records {
		if r.Record.Channel.Login == channel && visibleMessage(r) {
			out = append(out, r)
		}
	}
	return out
}
