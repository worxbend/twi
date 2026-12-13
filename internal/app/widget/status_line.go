package widget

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
	StatusWidthFullMetrics        = 96
	StatusWidthCompactMetrics     = 60
	StatusWidthChannelCount       = 26
	StatusWidthUnreadCount        = 34
	StatusWidthNotification       = 58
	StatusWidthFilterSummary      = 46
	StatusWidthFullFocusInfo      = 64
	StatusWidthFocusOnly          = 42
	StatusWidthFeedback           = 50
	StatusWidthChannelDetail      = 34
	StatusWidthDetailMultiChannel = 112
)

// StatusSeparator divides the status bar's segments.
const StatusSeparator = " | "

// StatusSnapshot is everything the status bar shows, read from the model
// once per frame. RenderStatusBar draws it without the model, so the bar is
// a pure function of these values.
type StatusSnapshot struct {
	// Recording is true while a history recorder is attached; RecorderErr
	// is its failure, once it has failed.
	Recording   bool
	RecorderErr error
	// Metrics are the telemetry segments; Live picks the LIVE badge style.
	Metrics []StatusMetric
	Live    bool
	Channel StatusChannel
	Alerts  StatusAlerts
	// Notices are the ones still visible at the frame time, the channel's
	// first; SendStatus is the channel's send state.
	Notices    []StatusNotice
	SendStatus string
	Focus      string
	Animation  display.MotionMode
}

// StatusChannel is the active channel the status bar names, with the count
// of open channels and of unread messages across them.
type StatusChannel struct {
	Open   bool
	Name   string
	Status livechat.ConnectionStatus
	Detail string
	Count  int
	Unread int
}

// StatusAlerts are the segments that report trouble or ask for attention.
type StatusAlerts struct {
	Dropped       uint64
	Malformed     uint64
	PendingClear  bool
	Notification  *SystemNotification
	FilterSummary string
}

// RenderStatusBar draws snapshot as one line, exactly width cells wide.
//
// The line is assembled as styled runs over a quiet surface: the channel
// and its connection state carry the accent/semantic colors, telemetry
// recedes through Muted, and status text uses HintText. Separators stay on
// Faint. Only badges that demand attention (live, recording, dropped
// messages, an armed confirmation) go solid.
// Every conditional in the segment builders below mirrors the historical
// plain-text assembly byte-for-byte, so width-budget behavior and the
// strings tests (and users) match on are unchanged.
func RenderStatusBar(snapshot StatusSnapshot, width int, tokens theme.Tokens) string {
	if width <= 0 {
		return ""
	}
	runs := []Run{{Text: " ", Foreground: tokens.Muted}}
	runs = append(runs, RecorderSegment(snapshot.Recording, snapshot.RecorderErr, tokens)...)
	runs = append(runs, MetricsSegment(snapshot.Metrics, snapshot.Live, width, tokens)...)
	runs = append(runs, ChannelSegments(snapshot.Channel, width, tokens)...)
	runs = append(runs, AlertSegments(snapshot.Alerts, width, tokens)...)
	runs = append(runs, DetailSegment(snapshot, width, tokens)...)
	runs = append(runs, FocusSegment(snapshot.Focus, snapshot.Animation, width, tokens)...)
	return RenderRuns(width, tokens.Surface, runs...)
}

// Separated puts the status separator in front of segments.
func Separated(tokens theme.Tokens, segments ...Run) []Run {
	return append([]Run{SeparatorRun(StatusSeparator, tokens)}, segments...)
}

// RecorderSegment is the history recorder's badge and its separator: REC
// while it records, ERROR and the failure once it fails, nothing without a
// recorder.
func RecorderSegment(recording bool, failure error, tokens theme.Tokens) []Run {
	if !recording {
		return nil
	}
	badge := Run{Text: "HISTORY REC", Foreground: tokens.OnSuccess, Background: tokens.Success, Bold: true}
	if failure != nil {
		badge = Run{Text: "HISTORY ERROR " + RedactCredentialText(failure.Error()), Foreground: tokens.OnError, Background: tokens.Error, Bold: true}
	}
	return []Run{badge, SeparatorRun(StatusSeparator, tokens)}
}

// MetricsSegment is the telemetry and its separator: every metric from
// StatusWidthFullMetrics, only the first from StatusWidthCompactMetrics.
func MetricsSegment(metrics []StatusMetric, live bool, width int, tokens theme.Tokens) []Run {
	if len(metrics) == 0 {
		return nil
	}
	switch {
	case width >= StatusWidthFullMetrics:
	case width >= StatusWidthCompactMetrics:
		metrics = metrics[:1]
	default:
		return nil
	}
	return append(StatusMetricRuns(metrics, live, tokens), SeparatorRun(StatusSeparator, tokens))
}

// ChannelSegments names the active channel and its connection state, then
// the channel and unread counts where they fit.
func ChannelSegments(channel StatusChannel, width int, tokens theme.Tokens) []Run {
	name := Run{Text: "no channel open", Foreground: tokens.Muted, Italic: true}
	if channel.Open {
		name = Run{
			Text:       fmt.Sprintf("#%s %s", channel.Name, channel.Status),
			Foreground: ConnectionStatusColor(channel.Status, tokens),
			Bold:       true,
		}
	}
	runs := []Run{name}
	if channel.Count > 1 && width >= StatusWidthChannelCount {
		runs = append(runs, Separated(tokens, Run{Text: fmt.Sprintf("channels=%d", channel.Count), Foreground: tokens.Muted})...)
	}
	if channel.Unread > 0 && width >= StatusWidthUnreadCount {
		unread := Run{Text: fmt.Sprintf("unread=%d", channel.Unread), Foreground: tokens.WarningText, Bold: true}
		runs = append(runs, Separated(tokens, unread)...)
	}
	return runs
}

// AlertSegments are the loss badges, the armed clear-chat prompt, the last
// system notification and the active filters, each behind a separator.
func AlertSegments(alerts StatusAlerts, width int, tokens theme.Tokens) []Run {
	var runs []Run
	// Dropped messages are shown unconditionally once any exist, at any width.
	// Chat quietly losing messages is exactly the thing a moderator must not
	// have to discover for themselves, so this outranks the decorations above
	// it in the same line.
	for _, segment := range LossSegments(alerts.Dropped, alerts.Malformed, tokens) {
		runs = append(runs, Separated(tokens, segment)...)
	}
	// The prompt is the whole point of the guard: an armed confirmation the
	// user cannot see is worse than no guard at all.
	if alerts.PendingClear {
		confirm := Run{Text: "clear chat? ctrl+L again to confirm", Foreground: tokens.WarningText, Bold: true}
		runs = append(runs, Separated(tokens, confirm)...)
	}
	if alerts.Notification != nil && width >= StatusWidthNotification {
		runs = append(runs, Separated(tokens, Run{Text: "notify: " + SystemNotificationSummary(*alerts.Notification), Foreground: tokens.Muted})...)
	}
	if alerts.FilterSummary != "" && width >= StatusWidthFilterSummary {
		runs = append(runs, Separated(tokens, Run{Text: "filter=" + alerts.FilterSummary, Foreground: tokens.Info})...)
	}
	return runs
}

// DetailSegment is the feedback slot when it has something and fits, else
// the connection detail where it fits.
func DetailSegment(snapshot StatusSnapshot, width int, tokens theme.Tokens) []Run {
	if feedback := FeedbackRuns(snapshot.Notices, snapshot.SendStatus, tokens); width >= StatusWidthFeedback && len(feedback) > 0 {
		return Separated(tokens, feedback...)
	}
	channel := snapshot.Channel
	if width >= StatusWidthChannelDetail && channel.Detail != "" && (channel.Count == 1 || width >= StatusWidthDetailMultiChannel) {
		return []Run{{Text: " - " + channel.Detail, Foreground: tokens.HintText}}
	}
	return nil
}

// FocusSegment names the focused pane, and the animation mode where it fits.
func FocusSegment(focus string, animation display.MotionMode, width int, tokens theme.Tokens) []Run {
	switch {
	case width >= StatusWidthFullFocusInfo:
		return []Run{{Text: fmt.Sprintf(" focus=%s animation=%s", focus, animation), Foreground: tokens.HintText}}
	case width >= StatusWidthFocusOnly:
		return []Run{{Text: " focus=" + focus, Foreground: tokens.HintText}}
	default:
		return nil
	}
}

// FeedbackRuns is the status line's feedback slot: each notice, then the
// channel's send status, joined by the status separator.
func FeedbackRuns(notices []StatusNotice, sendStatus string, tokens theme.Tokens) []Run {
	var runs []Run
	appendSegment := func(segment Run) {
		if len(runs) > 0 {
			runs = append(runs, SeparatorRun(StatusSeparator, tokens))
		}
		runs = append(runs, segment)
	}
	for _, notice := range notices {
		appendSegment(Run{Text: notice.Text, Foreground: NoticeColor(notice.Kind, tokens)})
	}
	if sendStatus != "" {
		appendSegment(Run{Text: sendStatus, Foreground: tokens.Muted})
	}
	return runs
}

// NoticeColor is the token a notice of kind is drawn in. Plain information
// stays quiet; progress, success and errors take their semantic colour.
func NoticeColor(kind NoticeKind, tokens theme.Tokens) string {
	switch kind {
	case NoticeProgress:
		return tokens.WarningText
	case NoticeSuccess:
		return tokens.SuccessText
	case NoticeError:
		return tokens.ErrorText
	default:
		return tokens.Muted
	}
}

// LossSegments returns one badge per kind of chat twi could not show:
// messages dropped by a full buffer, and notifications the transport skipped
// as malformed. A badge appears once its count is above zero.
func LossSegments(dropped, malformed uint64, tokens theme.Tokens) []Run {
	var segments []Run
	if dropped > 0 {
		segments = append(segments, Run{Text: fmt.Sprintf("dropped=%d", dropped), Foreground: tokens.OnError, Background: tokens.Error, Bold: true})
	}
	if malformed > 0 {
		malformedCount := Run{Text: fmt.Sprintf("malformed=%d", malformed), Foreground: tokens.WarningText, Bold: true}
		segments = append(segments, malformedCount)
	}
	return segments
}

// StatusMetricRuns styles the telemetry segments: LIVE and REC are solid
// badges in their semantic color (dimmed to a soft badge on the pulse's off
// beat), audience counts sit in Muted, and twi's own vitals use HintText.
// The single spaces joining segments take the following badge's background,
// which is what gives the badge its pill silhouette without changing the
// line's text.
func StatusMetricRuns(parts []StatusMetric, live bool, tokens theme.Tokens) []Run {
	runs := make([]Run, 0, len(parts)*2)
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, Run{Text: " ", Foreground: tokens.Faint})
		}
		switch part.Kind {
		case MetricLive:
			runs = append(runs, LiveBadgeRuns(part.Text, live, tokens)...)
		case MetricRecording:
			solid := !strings.HasPrefix(part.Text, "·")
			runs = append(runs, BadgeTextRun(part.Text, theme.KindError, solid, tokens))
		case MetricCount:
			runs = append(runs, Run{Text: part.Text, Foreground: tokens.Muted})
		default:
			runs = append(runs, Run{Text: part.Text, Foreground: tokens.HintText})
		}
	}
	return runs
}

// LiveBadgeRuns styles "LIVE 0:00" (or its pulsing "·LIVE" form, or OFFLINE):
// the badge word solid, the elapsed time beside it in the same hue.
func LiveBadgeRuns(text string, live bool, tokens theme.Tokens) []Run {
	if !live {
		return []Run{{Text: text, Foreground: tokens.Muted, Background: tokens.SurfaceHi, Bold: true}}
	}
	word, rest, _ := strings.Cut(text, " ")
	solid := !strings.HasPrefix(word, "·")
	runs := []Run{BadgeTextRun(word, theme.KindError, solid, tokens)}
	if rest != "" {
		runs = append(runs, Run{Text: " " + rest, Foreground: tokens.ErrorText})
	}
	return runs
}

// BadgeTextRun draws label as a solid kind-colored badge, or as the soft
// variant when solid is false (the pulse's dim beat). The label's own text
// never changes.
func BadgeTextRun(label string, kind theme.Kind, solid bool, tokens theme.Tokens) Run {
	if !solid {
		foreground, background := tokens.SoftBadge(kind)
		return Run{Text: label, Foreground: foreground, Background: background, Bold: true}
	}
	return Run{Text: label, Foreground: tokens.OnColor(kind), Background: tokens.Color(kind), Bold: true}
}

// ConnectionStatusColor maps a channel's connection state onto the semantic
// token that should announce it.
func ConnectionStatusColor(status livechat.ConnectionStatus, tokens theme.Tokens) string {
	switch status {
	case livechat.ConnectionConnected:
		return tokens.SuccessText
	case livechat.ConnectionConnecting, livechat.ConnectionReconnecting:
		return tokens.WarningText
	case livechat.ConnectionDisconnected, livechat.ConnectionFailed:
		return tokens.ErrorText
	default:
		return tokens.Muted
	}
}
