package livechat

import (
	"context"
	"fmt"
	"strings"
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
// free of the SQLite store until history's ports leave it (T-101 swaps this
// for history.Reader).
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
		tail = 200
	}
	tail = min(tail, 10000)
	feed, boundary, err := open(ctx, channels, tail)
	if err != nil {
		return nil, err
	}
	run, cancel := context.WithCancel(ctx)
	source := &HistorySource{messages: make(chan twitch.ChatMessage, 128), states: make(chan ConnectionState, 128), moderations: make(chan twitch.ModerationEvent, 128), cancel: cancel, done: make(chan struct{})}
	go source.run(run, feed, channels, boundary)
	return source, nil
}
func (c *HistorySource) Messages() <-chan twitch.ChatMessage        { return c.messages }
func (c *HistorySource) ConnectionStates() <-chan ConnectionState   { return c.states }
func (c *HistorySource) Moderations() <-chan twitch.ModerationEvent { return c.moderations }
func (c *HistorySource) Close() error                               { c.once.Do(c.cancel); <-c.done; return nil }
func (c *HistorySource) run(ctx context.Context, feed HistoryFeed, channels []string, boundary int64) {
	defer close(c.done)
	defer close(c.messages)
	defer close(c.states)
	defer close(c.moderations)
	defer feed.Close()
	state := func(value ConnectionState) { emitConnectionState(ctx, c.states, value) }
	fail := func(err error) {
		state(ConnectionState{Status: ConnectionFailed, Detail: "local history read failed", Err: err, At: time.Now()})
	}
	emit := func(stored HistoryRecord) bool {
		current, visible, err := feed.Refresh(ctx, stored)
		if err != nil {
			fail(err)
			return false
		}
		if !visible {
			return true
		}
		record := current.Record
		if record.Type == "message" && record.Deleted {
			return true
		}
		switch twitch.ModerationType(record.Type) {
		case twitch.ModerationAction, twitch.ModerationChatCleared, twitch.ModerationUserMessagesCleared, twitch.ModerationUserBanned, twitch.ModerationUserTimedOut, twitch.ModerationMessageDeleted:
			event := historyModerationEvent(record)
			select {
			case c.moderations <- event:
				return true
			case <-ctx.Done():
				return false
			}
		}
		message := historyChatMessage(record)
		select {
		case c.messages <- message:
			return true
		case <-ctx.Done():
			return false
		}
	}
	after := int64(0)
	for after < boundary {
		records, next, err := feed.ReadThrough(ctx, after, boundary, 128)
		if err != nil {
			fail(err)
			return
		}
		for _, record := range records {
			if !emit(record) {
				return
			}
		}
		after = next
	}
	after = boundary
	state(ConnectionState{Status: ConnectionConnected, Detail: "local history replay complete; read-only follow; capture coverage may be partial", At: time.Now()})
	timer := time.NewTicker(100 * time.Millisecond)
	defer timer.Stop()
	health := time.NewTicker(2 * time.Second)
	defer health.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			records, next, err := feed.ReadAfter(ctx, after, 128)
			if err != nil {
				fail(err)
				return
			}
			for _, record := range records {
				if !emit(record) {
					return
				}
			}
			after = next
		case <-health.C:
			captures, err := feed.Captures(ctx)
			if err != nil {
				fail(err)
				return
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
				state(ConnectionState{Status: connection, Channel: channel, Detail: detail, At: time.Now()})
			}
		}
	}
}
func historyChatMessage(record automation.Record) twitch.ChatMessage {
	kind := twitch.MessageTypeChat
	switch twitch.MessageType(record.MessageKind) {
	case twitch.MessageTypeAction, twitch.MessageTypeNotice, twitch.MessageTypeSystem:
		kind = twitch.MessageType(record.MessageKind)
	}
	if record.Type == "notice" {
		kind = twitch.MessageTypeNotice
	}
	if record.Type == "user_notice" {
		kind = twitch.MessageTypeNotice
		if record.SystemText != "" && record.Text != record.SystemText {
			record.Text = strings.TrimSpace(strings.Join(nonEmptyStrings(record.SystemText, record.Text), " "))
		}
	}
	message := twitch.ChatMessage{AuthorColor: record.AuthorColor, Bits: record.Bits, FirstMessage: record.FirstMessage, PlatformMessageType: record.PlatformMessageType, ID: record.ID, Channel: record.Channel.Login, ChannelID: record.Channel.ID, Timestamp: record.EventAt, AuthorID: record.Author.ID, AuthorLogin: record.Author.Login, DisplayName: record.Author.DisplayName, Text: record.Text, Type: kind, Provenance: twitch.Provenance{DeliveryID: record.DeliveryID, SourceMessageID: record.SourceMessageID}, SystemEventID: record.Reason}
	for _, badge := range record.Badges {
		message.Badges = append(message.Badges, twitch.Badge{SetID: badge.SetID, ID: badge.ID, Info: badge.Info})
	}
	for _, badge := range record.SourceBadges {
		message.SourceBadges = append(message.SourceBadges, twitch.Badge{SetID: badge.SetID, ID: badge.ID, Info: badge.Info})
	}
	if record.SourceChannel != nil {
		message.SourceChannelID = record.SourceChannel.ID
		message.SourceChannelLogin = record.SourceChannel.Login
	}
	if record.Reply != nil {
		message.Reply = &twitch.Reply{ParentMessageID: record.Reply.ParentID, ParentLogin: record.Reply.AuthorLogin, ParentText: record.Reply.Text}
	}
	for _, fragment := range record.Fragments {
		message.Fragments = append(message.Fragments, twitch.MessageFragment{Type: twitch.FragmentType(fragment.Type), Text: fragment.Text, Ref: twitch.AssetRef{ID: fragment.ID}, Bits: fragment.Bits, Tier: fragment.Tier})
	}
	if record.Type == "user_notice" && record.SystemText != "" && record.SystemText != record.Text {
		message.Fragments = noticeDisplayFragments(record.SystemText, record.Text, message.Fragments)
	}
	return message
}

func historyModerationEvent(record automation.Record) twitch.ModerationEvent {
	event := twitch.ModerationEvent{Type: twitch.ModerationType(record.Type), Channel: record.Channel.Login, RoomID: record.Channel.ID, Timestamp: record.EventAt, TargetUserID: record.TargetUserID, TargetLogin: record.Author.Login, TargetMessageID: record.TargetMessageID, DeliveryID: record.DeliveryID, Action: record.Action, Reason: record.Reason, Text: record.Text, TargetName: record.Author.DisplayName}
	if record.Moderator != nil {
		event.ModeratorID = record.Moderator.ID
		event.ModeratorLogin = record.Moderator.Login
		event.ModeratorName = record.Moderator.DisplayName
	}
	event.Parameters = map[string]string{}
	for key, value := range record.ModerationParameters {
		event.Parameters[key] = value
	}
	if record.BanDurationMS > 0 && record.BanDurationMS <= int64((1<<63-1)/time.Millisecond) {
		event.BanDuration = time.Duration(record.BanDurationMS) * time.Millisecond
	}
	if record.TimeoutExpiresAt != nil {
		event.ExpiresAt = *record.TimeoutExpiresAt
	}
	if record.SourceChannel != nil {
		event.SourceChannelID = record.SourceChannel.ID
		event.SourceChannelLogin = record.SourceChannel.Login
	}
	return event
}
