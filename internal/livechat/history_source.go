package livechat

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

// HistoryRecord is one stored history record and its local sequence number.
type HistoryRecord struct {
	Seq    int64
	Record automation.Record
}

// HistoryCapture reports whether a recorder session is covering a channel.
type HistoryCapture struct {
	Channel string
	Healthy bool
}

// HistoryFeed reads one channel selection from a local history store: the
// subset of the history reader the history source uses. It keeps livechat
// free of the SQLite store until T-102 moves the adapter out of the history
// root; importing history.Reader before then links SQLite into the TUI.
type HistoryFeed interface {
	// ReadThrough returns one page of records with after < seq <= through,
	// and the scan position the next page starts after.
	ReadThrough(ctx context.Context, after, through int64, limit int) ([]HistoryRecord, int64, error)
	// ReadAfter returns one page of records after after, up to the store's
	// current high-water mark, and the scan position the next page starts after.
	ReadAfter(ctx context.Context, after int64, limit int) ([]HistoryRecord, int64, error)
	// Refresh re-reads record under the current moderation state. visible
	// is false once the record is hidden.
	Refresh(ctx context.Context, record HistoryRecord) (current HistoryRecord, visible bool, err error)
	// Captures lists the store's recorder sessions.
	Captures(ctx context.Context) ([]HistoryCapture, error)
	Close() error
}

// HistoryOpener opens a feed over channels that starts tail records back in
// each channel. boundary is the sequence number the replay ends at.
type HistoryOpener func(ctx context.Context, channels []string, tail int) (feed HistoryFeed, boundary int64, err error)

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

var _ Source = (*HistorySource)(nil)

func NewHistorySource(ctx context.Context, open HistoryOpener, channels []string, tail int) (*HistorySource, error) {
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
	feed, boundary, err := open(ctx, channels, tail)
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
func (c *HistorySource) Messages() <-chan twitch.ChatMessage        { return c.messages }
func (c *HistorySource) ConnectionStates() <-chan ConnectionState   { return c.states }
func (c *HistorySource) Moderations() <-chan twitch.ModerationEvent { return c.moderations }
func (c *HistorySource) Close() error                               { c.once.Do(c.cancel); <-c.done; return nil }

// run is the source's goroutine: it replays up to boundary, then follows.
// It closes every stream and the feed when it returns.
func (c *HistorySource) run(ctx context.Context, feed HistoryFeed, channels []string, boundary int64) {
	defer close(c.done)
	defer close(c.messages)
	defer close(c.states)
	defer close(c.moderations)
	defer feed.Close()
	if !c.replay(ctx, feed, boundary) {
		return
	}
	c.emitState(ctx, ConnectionState{Status: ConnectionConnected, Detail: "local history replay complete; read-only follow; capture coverage may be partial", At: time.Now()})
	c.follow(ctx, feed, channels, boundary)
}

// replay delivers every record up to boundary, page by page. It reports
// false when the source must stop.
func (c *HistorySource) replay(ctx context.Context, feed HistoryFeed, boundary int64) bool {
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
func (c *HistorySource) follow(ctx context.Context, feed HistoryFeed, channels []string, after int64) {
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
func (c *HistorySource) reportCaptureHealth(ctx context.Context, feed HistoryFeed, channels []string) bool {
	captures, err := feed.Captures(ctx)
	if err != nil {
		c.fail(ctx, err)
		return false
	}
	for _, channel := range channels {
		healthy := false
		for _, capture := range captures {
			if capture.Channel == channel && capture.Healthy {
				healthy = true
				break
			}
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

func (c *HistorySource) deliverAll(ctx context.Context, feed HistoryFeed, records []HistoryRecord) bool {
	for _, record := range records {
		if !c.deliver(ctx, feed, record) {
			return false
		}
	}
	return true
}

// deliver re-reads stored under the current moderation state and sends it
// to its stream. It reports false when the source must stop.
func (c *HistorySource) deliver(ctx context.Context, feed HistoryFeed, stored HistoryRecord) bool {
	current, visible, err := feed.Refresh(ctx, stored)
	if err != nil {
		c.fail(ctx, err)
		return false
	}
	if !visible {
		return true
	}
	record := current.Record
	if record.Type == recordTypeMessage && record.Deleted {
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
