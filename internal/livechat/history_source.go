package livechat

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// historyDefaultTail is the per-channel scrollback replayed when the
	// caller asks for none; historyMaxTail caps a larger request.
	historyDefaultTail = 200
	historyMaxTail     = 10000
	// historyChannelBuffer is the capacity of each output stream.
	historyChannelBuffer = 128
	// historyReadBatch is the page size of every replay and follow read.
	historyReadBatch = 128
	// historyFollowPoll is how often follow reads records appended after the
	// replay boundary; historyHealthInterval is how often it reports whether
	// a recorder still covers each channel.
	historyFollowPoll     = 100 * time.Millisecond
	historyHealthInterval = 2 * time.Second
)

// errReplayStalled fails a replay whose feed returned a page that did not
// advance the scan position; looping on it would spin forever.
var errReplayStalled = errors.New("local history replay made no progress")

// HistorySource attaches read-only to an explicitly running local recorder.
// It replays bounded per-channel scrollback and follows local sequence numbers;
// it never opens a Twitch connection or starts a recorder.
type HistorySource struct {
	messages    chan twitch.ChatMessage
	states      chan ConnectionState
	moderations chan twitch.ModerationEvent
	cancel      context.CancelFunc
	done        chan struct{}
	once        sync.Once
}

// The shell finds these capabilities by type assertion, so a renamed method
// would switch one off silently.
var (
	_ Source           = (*HistorySource)(nil)
	_ ModerationSource = (*HistorySource)(nil)
)

// NewHistorySource opens the store through open, replays up to tail
// messages per channel (a default when tail <= 0, capped at
// historyMaxTail), then follows new records until ctx ends or Close. The
// caller owns the source and must Close it.
func NewHistorySource(ctx context.Context, open HistoryOpener, channels []string, tail int) (*HistorySource, error) {
	if open == nil {
		return nil, errors.New("history attachment requires store opener")
	}
	selected, err := twitch.ParseChannels(channels)
	if err != nil {
		return nil, err
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("history attachment requires explicit channels")
	}
	channels = twitch.ChannelLogins(selected)
	if tail <= 0 {
		tail = historyDefaultTail
	}
	tail = min(tail, historyMaxTail)
	feed, boundary, err := openHistoryFeed(ctx, open, channels, tail)
	if err != nil {
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	source := &HistorySource{
		messages:    make(chan twitch.ChatMessage, historyChannelBuffer),
		states:      make(chan ConnectionState, historyChannelBuffer),
		moderations: make(chan twitch.ModerationEvent, historyChannelBuffer),
		cancel:      cancel,
		done:        make(chan struct{}),
	}
	go source.run(run, feed, channels, boundary)
	return source, nil
}

// Messages returns the replayed and followed chat messages. It is closed
// when the source's goroutine ends.
func (c *HistorySource) Messages() <-chan twitch.ChatMessage { return c.messages }

// ConnectionStates returns the replay and follow status changes. It is
// closed when the source's goroutine ends.
func (c *HistorySource) ConnectionStates() <-chan ConnectionState { return c.states }

// Moderations returns the replayed and followed moderation events. It is
// closed when the source's goroutine ends.
func (c *HistorySource) Moderations() <-chan twitch.ModerationEvent { return c.moderations }

// Close stops the source's goroutine and waits for it. It is idempotent and
// always returns nil.
func (c *HistorySource) Close() error { c.once.Do(c.cancel); <-c.done; return nil }

// run is the source's goroutine: it replays up to boundary, then follows.
// It closes every stream and the feed when it returns.
func (c *HistorySource) run(ctx context.Context, feed historyFeed, channels []string, boundary int64) {
	defer close(c.done)
	defer close(c.messages)
	defer close(c.states)
	defer close(c.moderations)
	defer feed.Close()
	defer func() {
		noteConnectionPanic(recover(), func(state ConnectionState) { c.emitState(ctx, state) })
	}()
	if !c.replay(ctx, feed, boundary) {
		return
	}
	c.emitState(ctx, ConnectionState{Status: ConnectionConnected, Detail: "local history replay complete; read-only follow; capture coverage may be partial", At: time.Now()})
	c.follow(ctx, feed, channels, boundary)
}

// replay delivers every record up to boundary, page by page. It reports
// false when the source must stop.
func (c *HistorySource) replay(ctx context.Context, feed historyFeed, boundary int64) bool {
	after := int64(0)
	for after < boundary {
		records, next, err := feed.ReadThrough(ctx, after, boundary, historyReadBatch)
		if err != nil {
			c.fail(ctx, err)
			return false
		}
		if !c.deliverAll(ctx, feed, records) {
			return false
		}
		if next <= after {
			c.fail(ctx, errReplayStalled)
			return false
		}
		after = next
	}
	return true
}

// follow polls for records after after and reports capture health until ctx
// ends or a read fails.
func (c *HistorySource) follow(ctx context.Context, feed historyFeed, channels []string, after int64) {
	poll := time.NewTicker(historyFollowPoll)
	defer poll.Stop()
	health := time.NewTicker(historyHealthInterval)
	defer health.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			records, next, err := feed.ReadAfter(ctx, after, historyReadBatch)
			if err != nil {
				c.fail(ctx, err)
				return
			}
			if !c.deliverAll(ctx, feed, records) {
				return
			}
			after = next
		case <-health.C:
			if !c.reportCaptureHealth(ctx, feed, channels) {
				return
			}
		}
	}
}

// reportCaptureHealth emits one state per channel saying whether a healthy
// recorder covers it. It reports false when the capture read fails.
func (c *HistorySource) reportCaptureHealth(ctx context.Context, feed historyFeed, channels []string) bool {
	for _, channel := range channels {
		healthy, err := feed.covered(ctx, channel)
		if err != nil {
			c.fail(ctx, err)
			return false
		}
		connection := ConnectionDisconnected
		detail := "local history recorder unavailable; waiting for new local records"
		if healthy {
			connection = ConnectionConnected
			detail = "local history recorder active; read-only follow"
		}
		c.emitState(ctx, ConnectionState{Status: connection, Channel: channel, Detail: detail, At: time.Now()})
	}
	return true
}

func (c *HistorySource) deliverAll(ctx context.Context, feed historyFeed, records []history.StoredRecord) bool {
	for _, record := range records {
		if !c.deliver(ctx, feed, record) {
			return false
		}
	}
	return true
}

// deliver re-reads stored under the current moderation state and sends it
// to its stream. It reports false when the source must stop.
func (c *HistorySource) deliver(ctx context.Context, feed historyFeed, stored history.StoredRecord) bool {
	current, visible, err := feed.Refresh(ctx, stored)
	if err != nil {
		c.fail(ctx, err)
		return false
	}
	if !visible {
		return true
	}
	record := current.Record
	if history.KindOf(record) == history.KindMessage && record.Deleted {
		return true
	}
	if isModerationRecord(record) {
		select {
		case c.moderations <- historyModerationEvent(record):
			return true
		case <-ctx.Done():
			return false
		}
	}
	select {
	case c.messages <- historyChatMessage(record):
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *HistorySource) emitState(ctx context.Context, state ConnectionState) {
	emitConnectionState(ctx, c.states, state)
}

func (c *HistorySource) fail(ctx context.Context, err error) {
	c.emitState(ctx, ConnectionState{Status: ConnectionFailed, Detail: "local history read failed", Err: err, At: time.Now()})
}
