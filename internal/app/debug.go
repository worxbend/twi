package app

import (
	"context"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	debugKeyTextLength  = "text_length"
	debugKeyRawTagCount = "raw_tag_count"
	debugKeyChannel     = "channel"
	debugKeyChannelID   = "channel_id"
	debugKeyError       = "error"
	debugKeyHasError    = "has_error"
	debugKeyMessageID   = "message_id"
	debugKeyAuthorLogin = "author_login"
	debugKeyBadgeCount  = "badge_count"
)

// Debug event names. Log readers and tests match these strings, so a rename
// is a visible change.
const (
	debugEventAppStart                   = "app.start"
	debugEventMessageReceived            = "app.message.received"
	debugEventMessageStreamClosed        = "app.message_stream.closed"
	debugEventConnectionStateReceived    = "app.connection_state.received"
	debugEventConnectionStreamClosed     = "app.connection_stream.closed"
	debugEventSendQueued                 = "app.send.queued"
	debugEventSendStart                  = "app.send.start"
	debugEventSendComplete               = "app.send.complete"
	debugEventChannelOpened              = "app.channel.opened"
	debugEventChannelClosed              = "app.channel.closed"
	debugEventChannelJoinFailed          = "app.channel.join_failed"
	debugEventChannelPartFailed          = "app.channel.part_failed"
	debugEventChannelMetricsPollFailed   = "app.channel_metrics.poll_failed"
	debugEventStreamStatusResolveFailed  = "app.stream_status.resolve_failed"
	debugEventNotifyFailed               = "app.notify.failed"
	debugEventPreferencesExitSaveFailed  = "app.preferences.exit_save_failed"
	debugEventReconnectRequested         = "app.reconnect.requested"
	debugEventReconnectAlreadyInProgress = "app.reconnect.already_in_progress"
	debugEventReconnectUnavailable       = "app.reconnect.unavailable"
	// debugEventReconnectCompleted is logged for every terminal outcome of a
	// manual reconnect: success and each failure flavor.
	debugEventReconnectCompleted = "app.reconnect.completed"
)

func debugAppStart(m shellModel, source string, channels int) {
	m.debugLogger.Log(context.Background(), debugEventAppStart,
		slog.String("source", source),
		slog.Int("channels", channels),
		slog.String("animation_mode", string(m.motion.mode())),
		slog.Bool("mouse_enabled", m.mouseEnabled),
	)
}

func debugChatMessage(m shellModel, event string, msg twitch.ChatMessage) {
	if !m.debugLogger.Enabled() {
		return
	}
	m.debugLogger.Log(context.Background(), event, chatMessageDebugAttrs(msg)...)
}

func debugConnectionState(m shellModel, event string, state livechat.ConnectionState) {
	if !m.debugLogger.Enabled() {
		return
	}
	m.debugLogger.Log(context.Background(), event, connectionStateDebugAttrs(state)...)
}

func debugSendQueued(m shellModel, send queuedComposerSend) {
	m.debugLogger.Log(context.Background(), debugEventSendQueued, queuedSendDebugAttrs(send)...)
}

func debugSendStart(m shellModel, send queuedComposerSend) {
	m.debugLogger.Log(context.Background(), debugEventSendStart, queuedSendDebugAttrs(send)...)
}

func debugSendComplete(m shellModel, send queuedComposerSend, result livechat.SendResult, err error) {
	attrs := queuedSendDebugAttrs(send)
	attrs = append(attrs, sendResultDebugAttrs(result, err)...)
	m.debugLogger.Log(context.Background(), debugEventSendComplete, attrs...)
}

func debugChannelOpened(m shellModel, channel string) {
	m.debugLogger.Log(context.Background(), debugEventChannelOpened,
		slog.String(debugKeyChannel, channel),
		slog.Int("open_channels", len(m.channels.channelNames())),
	)
}

func debugChannelClosed(m shellModel, channel string) {
	m.debugLogger.Log(context.Background(), debugEventChannelClosed,
		slog.String(debugKeyChannel, channel),
		slog.Int("open_channels", len(m.channels.channelNames())),
	)
}

func debugChannelJoinFailed(m shellModel, channel string, err error) {
	m.debugLogger.Log(context.Background(), debugEventChannelJoinFailed,
		slog.String(debugKeyChannel, channel),
		debuglog.Err(debugKeyError, err),
	)
}

func debugChannelPartFailed(m shellModel, channel string, err error) {
	m.debugLogger.Log(context.Background(), debugEventChannelPartFailed,
		slog.String(debugKeyChannel, channel),
		debuglog.Err(debugKeyError, err),
	)
}

func connectionStateDebugAttrs(state livechat.ConnectionState) []slog.Attr {
	attrs := []slog.Attr{
		slog.String("status", string(state.Status)),
		slog.String(debugKeyChannel, state.Channel),
		slog.String("detail", state.Detail),
		slog.Bool(debugKeyHasError, state.Err != nil),
	}
	if state.Err != nil {
		attrs = append(attrs, debuglog.Err(debugKeyError, state.Err))
	}
	if !state.At.IsZero() {
		attrs = append(attrs, slog.Time("at", state.At))
	}
	return attrs
}

func chatMessageDebugAttrs(msg twitch.ChatMessage) []slog.Attr {
	attrs := []slog.Attr{
		slog.String(debugKeyMessageID, msg.ID),
		slog.String(debugKeyChannel, msg.Channel),
		slog.String(debugKeyChannelID, msg.ChannelID),
		slog.String("type", string(msg.Type)),
		slog.String(debugKeyAuthorLogin, msg.AuthorLogin),
		slog.String("author_id", msg.AuthorID),
		slog.String("display_name", msg.DisplayName),
		slog.Int(debugKeyTextLength, utf8.RuneCountInString(msg.Text)),
		slog.Int("fragment_count", len(msg.Fragments)),
		slog.Int("emote_count", len(msg.Emotes)),
		slog.Int(debugKeyBadgeCount, len(msg.Badges)),
		slog.Bool("has_reply", msg.Reply != nil),
		slog.Int(debugKeyRawTagCount, len(msg.RawTags)),
		slog.Bool("deleted", msg.Deleted),
	}
	if !msg.Timestamp.IsZero() {
		attrs = append(attrs, slog.Time("timestamp", msg.Timestamp))
	}
	return attrs
}

func queuedSendDebugAttrs(send queuedComposerSend) []slog.Attr {
	return []slog.Attr{
		slog.Int("send_id", send.ID),
		slog.String(debugKeyChannel, send.Channel),
		slog.Bool("is_reply", send.ReplyToMessageID != ""),
		slog.Bool("is_action", send.Action),
		slog.String("reply_to_message_id", send.ReplyToMessageID),
		slog.Int(debugKeyTextLength, utf8.RuneCountInString(send.Text)),
		slog.Int("draft_length", utf8.RuneCountInString(send.Draft)),
	}
}

func sendResultDebugAttrs(result livechat.SendResult, err error) []slog.Attr {
	attrs := []slog.Attr{
		slog.String(debugKeyMessageID, result.MessageID),
		slog.Bool("accepted", err == nil && !result.RateLimited),
		slog.Bool("rate_limited", result.RateLimited),
		slog.Int64("retry_after_ms", int64(result.RetryAfter/time.Millisecond)),
		slog.String("detail", result.Detail),
		slog.Bool(debugKeyHasError, err != nil),
	}
	if !result.AcceptedAt.IsZero() {
		attrs = append(attrs, slog.Time("accepted_at", result.AcceptedAt))
	}
	if err != nil {
		attrs = append(attrs, debuglog.Err(debugKeyError, err))
	}
	return attrs
}
