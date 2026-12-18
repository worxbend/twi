package historytest

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

func (m *Memory) BeginCapture(_ context.Context, channel, session string, transport automation.Transport, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.captures = append(m.captures, history.Capture{Channel: channel, Session: session, Transport: string(transport), Started: at, Heartbeat: at})
	return nil
}

func (m *Memory) Heartbeat(_ context.Context, session string, at time.Time) error {
	m.updateOpen(func(c history.Capture) bool { return c.Session == session }, func(c *history.Capture) { c.Heartbeat = at })
	return nil
}

func (m *Memory) EndCapture(_ context.Context, session string, at time.Time, clean bool) error {
	m.updateOpen(func(c history.Capture) bool { return c.Session == session }, endAt(at, clean))
	return nil
}

func (m *Memory) EndChannelCapture(_ context.Context, channel, session string, at time.Time, clean bool) error {
	m.updateOpen(func(c history.Capture) bool { return c.Channel == channel && c.Session == session }, endAt(at, clean))
	return nil
}

func (m *Memory) AddGap(_ context.Context, g history.Gap) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gaps = append(m.gaps, g)
	return nil
}

// Prune removes the oldest records received before r.Now minus r.Age, or
// only reports them when dry is set. It has no byte budget to enforce.
func (m *Memory) Prune(_ context.Context, r history.Retention, dry bool) (history.PruneReport, error) {
	out := history.PruneReport{DryRun: dry}
	if r.Age <= 0 || r.MaxBytes <= 0 {
		return out, errors.New("retention age and byte budget must be positive")
	}
	if r.Now.IsZero() {
		r.Now = time.Now().UTC()
	}
	cutoff := r.Now.Add(-r.Age)
	m.mu.Lock()
	defer m.mu.Unlock()
	expired := 0
	for expired < len(m.records) && m.records[expired].Record.ReceivedAt.Before(cutoff) {
		expired++
	}
	if expired == 0 {
		return out, nil
	}
	out.Records, out.Through = int64(expired), m.records[expired-1].Seq
	if !dry {
		m.records = slices.Clone(m.records[expired:])
		m.low = out.Through
	}
	return out, nil
}

// Captures returns the capture intervals the writer recorded, oldest first.
// Healthy is not computed.
func (m *Memory) Captures() []history.Capture {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.captures)
}

// Gaps returns the gaps the writer recorded, oldest first.
func (m *Memory) Gaps() []history.Gap {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.gaps)
}

// updateOpen applies update to every open capture interval match selects.
func (m *Memory) updateOpen(match func(history.Capture) bool, update func(*history.Capture)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.captures {
		if m.captures[i].Ended == nil && match(m.captures[i]) {
			update(&m.captures[i])
		}
	}
}

// endAt closes a capture interval at at.
func endAt(at time.Time, clean bool) func(*history.Capture) {
	return func(c *history.Capture) {
		c.Ended = &at
		c.Heartbeat = at
		c.Clean = clean
	}
}
