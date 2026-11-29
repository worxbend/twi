package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/theme"
)

// Minimum status bar widths at which each optional segment earns its room.
// Segments are dropped narrowest-first as the terminal shrinks, so every
// threshold is the width at which that segment starts to fit without pushing
// the channel name off the line.
const (
	statusWidthFullMetrics        = 96
	statusWidthCompactMetrics     = 60
	statusWidthChannelCount       = 26
	statusWidthUnreadCount        = 34
	statusWidthNotification       = 58
	statusWidthFilterSummary      = 46
	statusWidthFullFocusInfo      = 64
	statusWidthFocusOnly          = 42
	statusWidthFeedback           = 50
	statusWidthChannelDetail      = 34
	statusWidthDetailMultiChannel = 112
)

func (m shellModel) statusLine(width int) string {
	if width <= 0 {
		return ""
	}
	tokens := m.tokens()
	active := m.activeChannelState()
	channelCount := len(m.channels.channelNames())
	separator := " | "

	// The line is assembled as styled runs over a quiet surface: the channel
	// and its connection state carry the accent/semantic colors, telemetry
	// recedes through Muted to Faint, and only badges that demand attention
	// (live, recording, dropped messages, an armed confirmation) go solid.
	// Every conditional below mirrors the historical plain-text assembly
	// byte-for-byte, so width-budget behavior and the strings tests (and
	// users) match on are unchanged.
	runs := []run{{text: " ", foreground: tokens.Muted}}
	appendSegments := func(segments ...run) {
		runs = append(runs, segments...)
	}
	appendSeparated := func(segments ...run) {
		appendSegments(append([]run{separatorRun(separator, tokens)}, segments...)...)
	}

	if m.recorder != nil {
		if m.recorderError != nil {
			appendSegments(run{text: "HISTORY ERROR " + m.recorderError.Error(), foreground: tokens.OnError, background: tokens.Error, bold: true}, separatorRun(separator, tokens))
		} else {
			appendSegments(run{text: "HISTORY REC", foreground: tokens.OnSuccess, background: tokens.Success, bold: true}, separatorRun(separator, tokens))
		}
	}

	channelColor := tokens.Muted
	if !m.channels.empty() {
		channelColor = connectionStatusColor(active.status.Status, tokens)
	}
	if width >= statusWidthFullMetrics {
		appendSegments(m.statusMetricRuns(m.statusMetricParts(m.metricsNow(), m.debugRecording), tokens)...)
		appendSeparated()
	} else if width >= statusWidthCompactMetrics {
		parts := m.statusMetricParts(m.metricsNow(), m.debugRecording)
		appendSegments(m.statusMetricRuns(parts[:1], tokens)...)
		appendSeparated()
	}

	if m.channels.empty() {
		appendSegments(run{text: "no channel open", foreground: tokens.Muted, italic: true})
	} else {
		appendSegments(run{
			text:       fmt.Sprintf("#%s %s", active.name, active.status.Status),
			foreground: channelColor,
			bold:       true,
		})
	}
	if channelCount > 1 && width >= statusWidthChannelCount {
		appendSeparated(run{text: fmt.Sprintf("channels=%d", channelCount), foreground: tokens.Muted})
	}
	if totalUnread := m.channels.totalUnread(); totalUnread > 0 && width >= statusWidthUnreadCount {
		appendSeparated(run{text: fmt.Sprintf("unread=%d", totalUnread), foreground: tokens.Warning, bold: true})
	}
	// Dropped messages are shown unconditionally once any exist, at any width.
	// Chat quietly losing messages is exactly the thing a moderator must not
	// have to discover for themselves, so this outranks the decorations above
	// it in the same line.
	for _, segment := range lossSegments(m.droppedMessageCount(), malformedNotificationCount(m.services.client), tokens) {
		appendSeparated(segment)
	}
	// The prompt is the whole point of the guard: an armed confirmation the
	// user cannot see is worse than no guard at all.
	if m.pendingClearChat {
		appendSeparated(run{text: "clear chat? ctrl+L again to confirm", foreground: tokens.Warning, bold: true})
	}
	if m.notifications.last != nil && width >= statusWidthNotification {
		appendSeparated(run{text: "notify: " + systemNotificationSummary(*m.notifications.last), foreground: tokens.Muted})
	}
	if summary := active.messageFilters.summary(); summary != "" && width >= statusWidthFilterSummary {
		appendSeparated(run{text: "filter=" + summary, foreground: tokens.Info})
	}
	if feedback := feedbackRuns(m.frames.lastFrameAt, active.sending.statusText(), separator, tokens, active.notice, m.settings.notice); width >= statusWidthFeedback && len(feedback) > 0 {
		appendSeparated(feedback...)
	} else if width >= statusWidthChannelDetail && active.status.Detail != "" && (channelCount == 1 || width >= statusWidthDetailMultiChannel) {
		appendSegments(run{text: " - " + active.status.Detail, foreground: tokens.Faint})
	}
	if width >= statusWidthFullFocusInfo {
		appendSegments(run{text: fmt.Sprintf(" focus=%s animation=%s", m.focusName(), m.motion.mode()), foreground: tokens.Faint})
	} else if width >= statusWidthFocusOnly {
		appendSegments(run{text: fmt.Sprintf(" focus=%s", m.focusName()), foreground: tokens.Faint})
	}

	return renderRuns(width, tokens.Surface, runs...)
}

// feedbackRuns is the status line's feedback slot: each notice still visible
// at now, then the channel's send status, joined by separator.
func feedbackRuns(now time.Time, sendStatus, separator string, tokens theme.Tokens, notices ...statusNotice) []run {
	var runs []run
	appendSegment := func(segment run) {
		if len(runs) > 0 {
			runs = append(runs, separatorRun(separator, tokens))
		}
		runs = append(runs, segment)
	}
	for _, notice := range liveNotices(now, notices...) {
		appendSegment(run{text: notice.text, foreground: noticeColor(notice.kind, tokens)})
	}
	if sendStatus != "" {
		appendSegment(run{text: sendStatus, foreground: tokens.Muted})
	}
	return runs
}

// noticeColor is the token a notice of kind is drawn in. Plain information
// stays quiet; progress, success and errors take their semantic colour.
func noticeColor(kind noticeKind, tokens theme.Tokens) string {
	switch kind {
	case noticeProgress:
		return tokens.Warning
	case noticeSuccess:
		return tokens.Success
	case noticeError:
		return tokens.Error
	default:
		return tokens.Muted
	}
}

// lossSegments returns one badge per kind of chat twi could not show:
// messages dropped by a full buffer, and notifications the transport skipped
// as malformed. A badge appears once its count is above zero.
func lossSegments(dropped, malformed uint64, tokens theme.Tokens) []run {
	var segments []run
	if dropped > 0 {
		segments = append(segments, run{text: fmt.Sprintf("dropped=%d", dropped), foreground: tokens.OnError, background: tokens.Error, bold: true})
	}
	if malformed > 0 {
		segments = append(segments, run{text: fmt.Sprintf("malformed=%d", malformed), foreground: tokens.Warning, bold: true})
	}
	return segments
}

// statusMetricRuns styles the telemetry segments: LIVE and REC are solid
// badges in their semantic color (dimmed to a soft badge on the pulse's off
// beat), audience counts sit in Muted, and twi's own vitals recede to Faint.
// The single spaces joining segments take the following badge's background,
// which is what gives the badge its pill silhouette without changing the
// line's text.
func (m shellModel) statusMetricRuns(parts []statusMetric, tokens theme.Tokens) []run {
	runs := make([]run, 0, len(parts)*2)
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, run{text: " ", foreground: tokens.Faint})
		}
		switch part.kind {
		case metricLive:
			runs = append(runs, liveBadgeRuns(part.text, m.activeChannelState().stream.live, tokens)...)
		case metricRecording:
			solid := !strings.HasPrefix(part.text, "·")
			runs = append(runs, badgeTextRun(part.text, theme.KindError, solid, tokens))
		case metricCount:
			runs = append(runs, run{text: part.text, foreground: tokens.Muted})
		default:
			runs = append(runs, run{text: part.text, foreground: tokens.Faint})
		}
	}
	return runs
}

// liveBadgeRuns styles "LIVE 0:00" (or its pulsing "·LIVE" form, or OFFLINE):
// the badge word solid, the elapsed time beside it in the same hue.
func liveBadgeRuns(text string, live bool, tokens theme.Tokens) []run {
	if !live {
		return []run{{text: text, foreground: tokens.Muted, background: tokens.SurfaceHi, bold: true}}
	}
	word, rest, _ := strings.Cut(text, " ")
	solid := !strings.HasPrefix(word, "·")
	runs := []run{badgeTextRun(word, theme.KindError, solid, tokens)}
	if rest != "" {
		runs = append(runs, run{text: " " + rest, foreground: tokens.Error})
	}
	return runs
}

// badgeTextRun draws label as a solid kind-colored badge, or as the soft
// variant when solid is false (the pulse's dim beat). The label's own text
// never changes.
func badgeTextRun(label string, kind theme.Kind, solid bool, tokens theme.Tokens) run {
	if !solid {
		foreground, background := tokens.SoftBadge(kind)
		return run{text: label, foreground: foreground, background: background, bold: true}
	}
	return run{text: label, foreground: tokens.OnColor(kind), background: tokens.Color(kind), bold: true}
}

// connectionStatusColor maps a channel's connection state onto the semantic
// token that should announce it.
func connectionStatusColor(status livechat.ConnectionStatus, tokens theme.Tokens) string {
	switch status {
	case livechat.ConnectionConnected:
		return tokens.Success
	case livechat.ConnectionConnecting, livechat.ConnectionReconnecting:
		return tokens.Warning
	case livechat.ConnectionDisconnected, livechat.ConnectionFailed:
		return tokens.Error
	default:
		return tokens.Muted
	}
}
