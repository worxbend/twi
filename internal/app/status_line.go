package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/display"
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

// statusSeparator divides the status bar's segments.
const statusSeparator = " | "

// statusSnapshot is everything the status bar shows, read from the model
// once per frame. renderStatusBar draws it without the model, so the bar is
// a pure function of these values.
type statusSnapshot struct {
	// recording is true while a history recorder is attached; recorderErr
	// is its failure, once it has failed.
	recording   bool
	recorderErr error
	// metrics are the telemetry segments; live picks the LIVE badge style.
	metrics []statusMetric
	live    bool
	channel statusChannel
	alerts  statusAlerts
	// notices are the ones still visible at the frame time, the channel's
	// first; sendStatus is the channel's send state.
	notices    []statusNotice
	sendStatus string
	focus      string
	animation  display.MotionMode
}

// statusChannel is the active channel the status bar names, with the count
// of open channels and of unread messages across them.
type statusChannel struct {
	open   bool
	name   string
	status livechat.ConnectionStatus
	detail string
	count  int
	unread int
}

// statusAlerts are the segments that report trouble or ask for attention.
type statusAlerts struct {
	dropped       uint64
	malformed     uint64
	pendingClear  bool
	notification  *SystemNotification
	filterSummary string
}

func (m shellModel) statusLine(width int) string {
	return renderStatusBar(m.statusSnapshot(), width, m.tokens())
}

// statusSnapshot reads what the status bar shows from the model.
func (m shellModel) statusSnapshot() statusSnapshot {
	active := m.activeChannelState()
	return statusSnapshot{
		recording:   m.recorder != nil,
		recorderErr: m.recorderError,
		metrics:     m.statusMetricParts(m.metricsNow(), m.debugRecording),
		live:        active.stream.live,
		channel: statusChannel{
			open:   !m.channels.empty(),
			name:   active.name,
			status: active.status.Status,
			detail: active.status.Detail,
			count:  len(m.channels.channelNames()),
			unread: m.channels.totalUnread(),
		},
		alerts: statusAlerts{
			dropped:       m.droppedMessageCount(),
			malformed:     malformedNotificationCount(m.services.client),
			pendingClear:  m.pendingClearChat,
			notification:  m.notifications.last,
			filterSummary: active.messageFilters.summary(),
		},
		notices:    liveNotices(m.frames.lastFrameAt, active.notice, m.settings.notice),
		sendStatus: active.sending.statusText(),
		focus:      m.focusName(),
		animation:  m.motion.mode(),
	}
}

// renderStatusBar draws snapshot as one line, exactly width cells wide.
//
// The line is assembled as styled runs over a quiet surface: the channel
// and its connection state carry the accent/semantic colors, telemetry
// recedes through Muted to Faint, and only badges that demand attention
// (live, recording, dropped messages, an armed confirmation) go solid.
// Every conditional in the segment builders below mirrors the historical
// plain-text assembly byte-for-byte, so width-budget behavior and the
// strings tests (and users) match on are unchanged.
func renderStatusBar(snapshot statusSnapshot, width int, tokens theme.Tokens) string {
	if width <= 0 {
		return ""
	}
	runs := []run{{text: " ", foreground: tokens.Muted}}
	runs = append(runs, recorderSegment(snapshot.recording, snapshot.recorderErr, tokens)...)
	runs = append(runs, metricsSegment(snapshot.metrics, snapshot.live, width, tokens)...)
	runs = append(runs, channelSegments(snapshot.channel, width, tokens)...)
	runs = append(runs, alertSegments(snapshot.alerts, width, tokens)...)
	runs = append(runs, detailSegment(snapshot, width, tokens)...)
	runs = append(runs, focusSegment(snapshot.focus, snapshot.animation, width, tokens)...)
	return renderRuns(width, tokens.Surface, runs...)
}

// separated puts the status separator in front of segments.
func separated(tokens theme.Tokens, segments ...run) []run {
	return append([]run{separatorRun(statusSeparator, tokens)}, segments...)
}

// recorderSegment is the history recorder's badge and its separator: REC
// while it records, ERROR and the failure once it fails, nothing without a
// recorder.
func recorderSegment(recording bool, failure error, tokens theme.Tokens) []run {
	if !recording {
		return nil
	}
	badge := run{text: "HISTORY REC", foreground: tokens.OnSuccess, background: tokens.Success, bold: true}
	if failure != nil {
		badge = run{text: "HISTORY ERROR " + failure.Error(), foreground: tokens.OnError, background: tokens.Error, bold: true}
	}
	return []run{badge, separatorRun(statusSeparator, tokens)}
}

// metricsSegment is the telemetry and its separator: every metric from
// statusWidthFullMetrics, only the first from statusWidthCompactMetrics.
func metricsSegment(metrics []statusMetric, live bool, width int, tokens theme.Tokens) []run {
	switch {
	case width >= statusWidthFullMetrics:
	case width >= statusWidthCompactMetrics:
		metrics = metrics[:1]
	default:
		return nil
	}
	return append(statusMetricRuns(metrics, live, tokens), separatorRun(statusSeparator, tokens))
}

// channelSegments names the active channel and its connection state, then
// the channel and unread counts where they fit.
func channelSegments(channel statusChannel, width int, tokens theme.Tokens) []run {
	name := run{text: "no channel open", foreground: tokens.Muted, italic: true}
	if channel.open {
		name = run{
			text:       fmt.Sprintf("#%s %s", channel.name, channel.status),
			foreground: connectionStatusColor(channel.status, tokens),
			bold:       true,
		}
	}
	runs := []run{name}
	if channel.count > 1 && width >= statusWidthChannelCount {
		runs = append(runs, separated(tokens, run{text: fmt.Sprintf("channels=%d", channel.count), foreground: tokens.Muted})...)
	}
	if channel.unread > 0 && width >= statusWidthUnreadCount {
		runs = append(runs, separated(tokens, run{text: fmt.Sprintf("unread=%d", channel.unread), foreground: tokens.Warning, bold: true})...)
	}
	return runs
}

// alertSegments are the loss badges, the armed clear-chat prompt, the last
// system notification and the active filters, each behind a separator.
func alertSegments(alerts statusAlerts, width int, tokens theme.Tokens) []run {
	var runs []run
	// Dropped messages are shown unconditionally once any exist, at any width.
	// Chat quietly losing messages is exactly the thing a moderator must not
	// have to discover for themselves, so this outranks the decorations above
	// it in the same line.
	for _, segment := range lossSegments(alerts.dropped, alerts.malformed, tokens) {
		runs = append(runs, separated(tokens, segment)...)
	}
	// The prompt is the whole point of the guard: an armed confirmation the
	// user cannot see is worse than no guard at all.
	if alerts.pendingClear {
		runs = append(runs, separated(tokens, run{text: "clear chat? ctrl+L again to confirm", foreground: tokens.Warning, bold: true})...)
	}
	if alerts.notification != nil && width >= statusWidthNotification {
		runs = append(runs, separated(tokens, run{text: "notify: " + systemNotificationSummary(*alerts.notification), foreground: tokens.Muted})...)
	}
	if alerts.filterSummary != "" && width >= statusWidthFilterSummary {
		runs = append(runs, separated(tokens, run{text: "filter=" + alerts.filterSummary, foreground: tokens.Info})...)
	}
	return runs
}

// detailSegment is the feedback slot when it has something and fits, else
// the connection detail where it fits.
func detailSegment(snapshot statusSnapshot, width int, tokens theme.Tokens) []run {
	if feedback := feedbackRuns(snapshot.notices, snapshot.sendStatus, tokens); width >= statusWidthFeedback && len(feedback) > 0 {
		return separated(tokens, feedback...)
	}
	channel := snapshot.channel
	if width >= statusWidthChannelDetail && channel.detail != "" && (channel.count == 1 || width >= statusWidthDetailMultiChannel) {
		return []run{{text: " - " + channel.detail, foreground: tokens.Faint}}
	}
	return nil
}

// focusSegment names the focused pane, and the animation mode where it fits.
func focusSegment(focus string, animation display.MotionMode, width int, tokens theme.Tokens) []run {
	switch {
	case width >= statusWidthFullFocusInfo:
		return []run{{text: fmt.Sprintf(" focus=%s animation=%s", focus, animation), foreground: tokens.Faint}}
	case width >= statusWidthFocusOnly:
		return []run{{text: " focus=" + focus, foreground: tokens.Faint}}
	default:
		return nil
	}
}

// feedbackRuns is the status line's feedback slot: each notice, then the
// channel's send status, joined by the status separator.
func feedbackRuns(notices []statusNotice, sendStatus string, tokens theme.Tokens) []run {
	var runs []run
	appendSegment := func(segment run) {
		if len(runs) > 0 {
			runs = append(runs, separatorRun(statusSeparator, tokens))
		}
		runs = append(runs, segment)
	}
	for _, notice := range notices {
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
func statusMetricRuns(parts []statusMetric, live bool, tokens theme.Tokens) []run {
	runs := make([]run, 0, len(parts)*2)
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, run{text: " ", foreground: tokens.Faint})
		}
		switch part.kind {
		case metricLive:
			runs = append(runs, liveBadgeRuns(part.text, live, tokens)...)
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
