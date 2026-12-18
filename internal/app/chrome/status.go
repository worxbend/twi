package chrome

import (
	"strconv"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/theme"
)

// StatusSnapshot is everything the status bar shows, read from the model
// once per frame. RenderStatusBar draws it without the model, so the bar is
// a pure function of these values.
type StatusSnapshot struct {
	History History
	Stream  Stream
	Account Account
	Vitals  Vitals
	Channel StatusChannel
	Alerts  StatusAlerts
	// Notices are the ones still visible at the frame time, the channel's
	// first; SendStatus is the channel's send state.
	Notices    []widget.StatusNotice
	SendStatus string
	Focus      string
	Animation  display.MotionMode
	// Pulse is the LIVE and REC badges' beat (see Pulse). DebugRec is twi's
	// own debug-log recording, the REC badge.
	Pulse    bool
	DebugRec bool
}

// History is the chat history recorder: Recording while one is attached,
// Err once it has failed.
type History struct {
	Recording bool
	Err       error
}

// Stream is the active channel's broadcast status. Known is false until a
// Get Streams poll answers, and then the bar claims neither LIVE nor OFFLINE.
type Stream struct {
	Known, Live bool
	Uptime      time.Duration
	Viewers     int
}

// Account is the logged-in account's audience, shown only while its own
// channel is active.
type Account struct {
	Followers, Subs           int
	FollowersKnown, SubsKnown bool
}

// Vitals is twi's own process telemetry.
type Vitals struct {
	CPU      float64
	CPUKnown bool
	MemoryMB float64
	FPS      float64
	ChatKBps float64
}

// StatusChannel is the active channel's connection state, with the count of
// open channels and of unread messages across them. The channel's name is
// the tab bar's identity chip, right above.
type StatusChannel struct {
	Open   bool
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
	Notification  *widget.SystemNotification
	FilterSummary string
}

// Segment priorities: a status bar short of room gives up the lowest first.
// An armed confirmation outranks everything, since a prompt the user cannot
// see is worse than none; a failed history recorder comes next, then the
// connection state, the losses a moderator must not have to discover, and
// whether chat is being recorded at all; twi's own telemetry goes first.
const (
	PriorityClearPrompt = 110
	PriorityHistoryErr  = 105
	PriorityConnection  = 100
	PriorityDropped     = 95
	PriorityMalformed   = 85
	PriorityHistoryRec  = 82
	PriorityLive        = 80
	PriorityUnread      = 70
	PriorityChannels    = 65
	PriorityNotice      = 60
	PrioritySendStatus  = 58
	PriorityFilter      = 55
	PriorityFocus       = 52
	PriorityUptime      = 50
	PriorityViewers     = 45
	PriorityOffline     = 44
	PriorityDebugRec    = 35
	PriorityFollowers   = 30
	PrioritySubs        = 29
	PriorityNotify      = 25
	PriorityDetail      = 20
	PriorityMemory      = 14
	PriorityCPU         = 12
	PriorityChatRate    = 11
	PriorityFPS         = 10
	PriorityAnimation   = 5
)

// RenderStatusBar draws snapshot as one line exactly width cells wide on the
// surface token: state on the left, compact telemetry on the right.
func RenderStatusBar(snapshot StatusSnapshot, width int, tokens theme.Tokens) string {
	placed := FitStrip(StatusSegments(snapshot, tokens), width)
	return RenderStrip(placed, width, StripStyle{Background: tokens.Surface, Separator: tokens.Faint})
}

// StatusSegments is every segment snapshot has to show, in display order.
func StatusSegments(snapshot StatusSnapshot, tokens theme.Tokens) []Segment {
	segments := make([]Segment, 0, 24)
	segments = append(segments, historySegments(snapshot.History, tokens)...)
	segments = append(segments, streamSegments(snapshot, tokens)...)
	segments = append(segments, channelSegments(snapshot.Channel, tokens)...)
	segments = append(segments, alertSegments(snapshot.Alerts, tokens)...)
	segments = append(segments, feedbackSegments(snapshot, tokens)...)
	return append(segments, telemetrySegments(snapshot, tokens)...)
}

func historySegments(history History, tokens theme.Tokens) []Segment {
	switch {
	case !history.Recording:
		return nil
	case history.Err != nil:
		text := " HISTORY ERROR " + widget.RedactCredentialText(history.Err.Error()) + " "
		pill := widget.Run{Text: text, Foreground: tokens.OnError, Background: tokens.Error, Bold: true}
		return []Segment{{Runs: []widget.Run{pill}, Priority: PriorityHistoryErr, Pill: true, Elastic: true}}
	default:
		pill := widget.Run{Text: " HISTORY REC ", Foreground: tokens.OnSuccess, Background: tokens.Success, Bold: true}
		return []Segment{{Runs: []widget.Run{pill}, Priority: PriorityHistoryRec, Pill: true}}
	}
}

// streamSegments is the on-air state: the LIVE pill, uptime and audience,
// or OFFLINE, then the debug REC pill.
func streamSegments(snapshot StatusSnapshot, tokens theme.Tokens) []Segment {
	stream, account := snapshot.Stream, snapshot.Account
	var segments []Segment
	switch {
	case !stream.Known:
	case stream.Live:
		segments = append(segments,
			pillSegment(pulseBadge(" ● LIVE ", snapshot.Pulse, tokens), PriorityLive),
			textSegment(PriorityUptime, widget.Run{Text: Elapsed(stream.Uptime), Foreground: tokens.ErrorText}),
		)
		if stream.Viewers > 0 {
			segments = append(segments, countSegment(stream.Viewers, " viewers", PriorityViewers, tokens))
		}
	default:
		offline := widget.Run{Text: " OFFLINE ", Foreground: tokens.HintText, Background: tokens.SurfaceHi, Bold: true}
		segments = append(segments, pillSegment(offline, PriorityOffline))
	}
	if account.FollowersKnown {
		segments = append(segments, countSegment(account.Followers, " followers", PriorityFollowers, tokens))
	}
	if account.SubsKnown {
		segments = append(segments, countSegment(account.Subs, " subs", PrioritySubs, tokens))
	}
	if snapshot.DebugRec {
		segments = append(segments, pillSegment(pulseBadge(" REC ", snapshot.Pulse, tokens), PriorityDebugRec))
	}
	return segments
}

// pulseBadge is an error-hued badge: solid on the bright beat, the soft
// variant on the dim one. Its text never changes, so nothing shifts.
func pulseBadge(label string, bright bool, tokens theme.Tokens) widget.Run {
	if !bright {
		foreground, background := tokens.SoftBadge(theme.KindError)
		return widget.Run{Text: label, Foreground: foreground, Background: background, Bold: true}
	}
	return widget.Run{Text: label, Foreground: tokens.OnError, Background: tokens.Error, Bold: true}
}

// channelSegments is the connection dot and state word, and the unread
// count across channels.
func channelSegments(channel StatusChannel, tokens theme.Tokens) []Segment {
	if !channel.Open {
		quiet := widget.Run{Text: "no channel open", Foreground: tokens.HintText, Italic: true}
		return []Segment{textSegment(PriorityConnection, quiet)}
	}
	color := widget.ConnectionStatusColor(channel.Status, tokens)
	segments := []Segment{textSegment(PriorityConnection,
		widget.Run{Text: "● ", Foreground: color},
		widget.Run{Text: string(channel.Status), Foreground: color, Bold: true},
	)}
	if channel.Unread > 0 {
		unread := widget.Run{Text: Thousands(channel.Unread) + " unread", Foreground: tokens.WarningText, Bold: true}
		segments = append(segments, textSegment(PriorityUnread, unread))
	}
	return segments
}

// alertSegments are the loss badges, the armed clear-chat prompt, the last
// system notification and the active filters.
func alertSegments(alerts StatusAlerts, tokens theme.Tokens) []Segment {
	var segments []Segment
	if alerts.Dropped > 0 {
		text := " " + strconv.FormatUint(alerts.Dropped, 10) + " dropped "
		segments = append(segments, pillSegment(widget.Run{Text: text, Foreground: tokens.OnError, Background: tokens.Error, Bold: true}, PriorityDropped))
	}
	if alerts.Malformed > 0 {
		text := strconv.FormatUint(alerts.Malformed, 10) + " malformed"
		segments = append(segments, textSegment(PriorityMalformed, widget.Run{Text: text, Foreground: tokens.WarningText, Bold: true}))
	}
	if alerts.PendingClear {
		prompt := widget.Run{Text: "clear chat? ctrl+L again to confirm", Foreground: tokens.WarningText, Bold: true}
		segments = append(segments, elastic(textSegment(PriorityClearPrompt, prompt)))
	}
	if alerts.Notification != nil {
		summary := widget.SystemNotificationSummary(*alerts.Notification)
		segments = append(segments, elastic(labeled("notify ", summary, PriorityNotify, tokens)))
	}
	if alerts.FilterSummary != "" {
		filter := textSegment(PriorityFilter,
			widget.Run{Text: "filter ", Foreground: tokens.HintText},
			widget.Run{Text: alerts.FilterSummary, Foreground: tokens.AccentText})
		segments = append(segments, elastic(filter))
	}
	return segments
}

// feedbackSegments is each live notice and the send status as segments of
// their own, or the connection detail when there is no feedback.
func feedbackSegments(snapshot StatusSnapshot, tokens theme.Tokens) []Segment {
	segments := make([]Segment, 0, len(snapshot.Notices)+1)
	for _, notice := range snapshot.Notices {
		run := widget.Run{Text: notice.Text, Foreground: widget.NoticeColor(notice.Kind, tokens)}
		segments = append(segments, elastic(textSegment(PriorityNotice, run)))
	}
	if snapshot.SendStatus != "" {
		run := widget.Run{Text: snapshot.SendStatus, Foreground: tokens.HintText}
		segments = append(segments, elastic(textSegment(PrioritySendStatus, run)))
	}
	if len(segments) == 0 && snapshot.Channel.Detail != "" {
		run := widget.Run{Text: snapshot.Channel.Detail, Foreground: tokens.HintText}
		segments = append(segments, elastic(textSegment(PriorityDetail, run)))
	}
	return segments
}

// telemetrySegments is the right zone: twi's vitals, the open channel
// count, the focused pane and the animation mode, as label/value pairs.
func telemetrySegments(snapshot StatusSnapshot, tokens theme.Tokens) []Segment {
	vitals := snapshot.Vitals
	segments := make([]Segment, 0, 7)
	if vitals.CPUKnown {
		segments = append(segments, labeled("cpu ", formatFixed(vitals.CPU, 0)+"%", PriorityCPU, tokens))
	}
	segments = append(segments,
		labeled("mem ", formatFixed(vitals.MemoryMB, 0)+"MB", PriorityMemory, tokens),
		labeled("fps ", formatFixed(vitals.FPS, 0), PriorityFPS, tokens),
		labeled("chat ", formatFixed(vitals.ChatKBps, 1)+"KB/s", PriorityChatRate, tokens),
	)
	if snapshot.Channel.Count > 1 {
		segments = append(segments, labeled("channels ", strconv.Itoa(snapshot.Channel.Count), PriorityChannels, tokens))
	}
	if snapshot.Focus != "" {
		segments = append(segments, labeled("focus ", snapshot.Focus, PriorityFocus, tokens))
	}
	if snapshot.Animation != "" {
		segments = append(segments, labeled("anim ", string(snapshot.Animation), PriorityAnimation, tokens))
	}
	for index := range segments {
		segments[index].Zone = ZoneRight
	}
	return segments
}

func textSegment(priority int, runs ...widget.Run) Segment {
	return Segment{Runs: runs, Priority: priority}
}

func pillSegment(pill widget.Run, priority int) Segment {
	return Segment{Runs: []widget.Run{pill}, Priority: priority, Pill: true}
}

func elastic(segment Segment) Segment {
	segment.Elastic = true
	return segment
}

// labeled is a quiet label and its value in body text.
func labeled(label, value string, priority int, tokens theme.Tokens) Segment {
	return textSegment(priority,
		widget.Run{Text: label, Foreground: tokens.HintText},
		widget.Run{Text: value, Foreground: tokens.Text})
}

// countSegment is a count in body text and its quiet noun: "1,284 viewers".
func countSegment(count int, noun string, priority int, tokens theme.Tokens) Segment {
	return textSegment(priority,
		widget.Run{Text: Thousands(count), Foreground: tokens.Text},
		widget.Run{Text: noun, Foreground: tokens.HintText})
}

func formatFixed(value float64, decimals int) string {
	return strconv.FormatFloat(value, 'f', decimals, 64)
}
