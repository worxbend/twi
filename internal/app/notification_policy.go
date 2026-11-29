package app

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/notify"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// systemNotificationWindow is how often one kind of event may notify per
// channel. More of the same kind inside it are counted, and one summary
// reports them when it closes.
const systemNotificationWindow = 5 * time.Second

func systemNotificationFromMessage(message twitch.ChatMessage) (SystemNotification, bool) {
	eventID := normalizedSystemEventID(message)
	if eventID == "" {
		return SystemNotification{}, false
	}

	channel := twitch.NormalizeChannel(message.Channel)
	return SystemNotification{
		Title:   systemNotificationTitle(eventID, channel, 1),
		Body:    strings.TrimSpace(message.Text),
		Channel: channel,
		EventID: eventID,
	}, true
}

// systemNotificationTitle names the kind of event, how many when a summary
// covers more than one, and the channel: "Gift subscription x12 in #chan".
func systemNotificationTitle(eventID, channel string, count int) string {
	title := systemEventLabel(eventID)
	if title == "" {
		title = "Twitch event"
	}
	if count > 1 {
		title = fmt.Sprintf("%s x%d", title, count)
	}
	if channel != "" {
		title = fmt.Sprintf("%s in #%s", title, channel)
	}
	return title
}

func normalizedSystemEventID(message twitch.ChatMessage) string {
	if eventID := strings.ToLower(strings.TrimSpace(message.SystemEventID)); eventID != "" {
		return eventID
	}
	if message.Type == twitch.MessageTypeSystem {
		return "system"
	}
	return ""
}

func systemEventLabel(eventID string) string {
	switch strings.ToLower(strings.TrimSpace(eventID)) {
	case "raid":
		return "Raid"
	case "unraid":
		return "Raid ended"
	case "sub", "resub", "multimonthsub":
		return "Subscription"
	case "subgift", "anonsubgift", "submysterygift":
		return "Gift subscription"
	case "giftpaidupgrade", "anongiftpaidupgrade":
		return "Gift upgrade"
	case "rewardgift":
		return "Reward gift"
	case "bitsbadgetier":
		return "Bits badge"
	case "announcement":
		return "Announcement"
	case "charitydonation":
		return "Charity donation"
	case "ritual":
		return "Ritual"
	case "system":
		return "System"
	default:
		return humanizeSystemEventID(eventID)
	}
}

func humanizeSystemEventID(eventID string) string {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return ""
	}
	parts := strings.FieldsFunc(eventID, func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	})
	if len(parts) == 0 {
		return eventID
	}
	for i, part := range parts {
		part = strings.ToLower(part)
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func systemNotificationSummary(notification SystemNotification) string {
	summary := strings.TrimSpace(notification.Title)
	body := strings.TrimSpace(notification.Body)
	if body == "" {
		return summary
	}
	if summary == "" {
		return body
	}
	if strings.EqualFold(summary, body) {
		return summary
	}
	return summary + ": " + body
}

func maybeNotifyForSystemEvent(m *shellModel, message twitch.ChatMessage) tea.Cmd {
	if !shouldNotifyForSystemEvent(*m, message) {
		return nil
	}
	if message.Channel == "" {
		message.Channel = activeChannelName(*m)
	}
	notification, ok := systemNotificationFromMessage(message)
	if !ok {
		return nil
	}
	deliver, ok, flush := m.notifications.admit(notification)
	if !ok {
		return flush
	}
	return systemNotificationCommand(lifetimeContext(*m), m.services.systemNotifier, m.debugLogger, deliver)
}

func shouldNotifyForSystemEvent(m shellModel, message twitch.ChatMessage) bool {
	if _, ok := systemNotificationFromMessage(message); !ok {
		return false
	}
	if !messageTargetsActiveChannel(m, message) {
		return true
	}
	if !m.terminalFocused {
		return true
	}
	return m.focus != focusChat || anyOverlayOpen(m)
}

// systemNotificationFlushMsg arrives when a window that held events back
// closes. held is the first event it held.
type systemNotificationFlushMsg struct {
	held SystemNotification
}

// systemNotifications throttles system-event notifications per kind and
// channel, and keeps the last one delivered for the status line.
type systemNotifications struct {
	last     *SystemNotification
	throttle *notify.Throttle
}

func newSystemNotifications(clock reveal.Clock) systemNotifications {
	now := time.Now
	if clock != nil {
		now = clock.Now
	}
	return systemNotifications{throttle: notify.NewThrottle(systemNotificationWindow, now)}
}

// admit passes one event's notification through the throttle. ok reports
// that deliver goes out now. Otherwise the event is held, and flush, when
// not nil, reports the held events once the window closes.
func (n *systemNotifications) admit(notification SystemNotification) (deliver SystemNotification, ok bool, flush tea.Cmd) {
	// The count-1 title names the kind and the channel: the throttle key.
	admission := n.throttle.Admit(notification.Title)
	if admission.Count > 0 {
		return n.record(notification, admission.Count), true, nil
	}
	if admission.FlushAfter <= 0 {
		return SystemNotification{}, false, nil
	}
	return SystemNotification{}, false, tea.Tick(admission.FlushAfter, func(time.Time) tea.Msg {
		return systemNotificationFlushMsg{held: notification}
	})
}

// release returns the summary of the events held in a closed window, if
// any are still held.
func (n *systemNotifications) release(msg systemNotificationFlushMsg) (SystemNotification, bool) {
	count := n.throttle.Flush(msg.held.Title)
	if count == 0 {
		return SystemNotification{}, false
	}
	return n.record(msg.held, count), true
}

// record makes notification cover count events and remembers it as the
// last one delivered. A summary drops the body: one event's text cannot
// speak for the others.
func (n *systemNotifications) record(notification SystemNotification, count int) SystemNotification {
	if count > 1 {
		notification.Title = systemNotificationTitle(notification.EventID, notification.Channel, count)
		notification.Body = ""
	}
	n.last = &notification
	return notification
}
