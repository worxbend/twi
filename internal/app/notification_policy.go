package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/twitch"
)

func systemNotificationFromMessage(message twitch.ChatMessage) (SystemNotification, bool) {
	eventID := normalizedSystemEventID(message)
	if eventID == "" {
		return SystemNotification{}, false
	}

	channel := twitch.NormalizeChannel(message.Channel)
	title := systemEventLabel(eventID)
	if title == "" {
		title = "Twitch event"
	}
	if channel != "" {
		title = fmt.Sprintf("%s in #%s", title, channel)
	}

	return SystemNotification{
		Title:   title,
		Body:    strings.TrimSpace(message.Text),
		Channel: channel,
		EventID: eventID,
	}, true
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

func (m *shellModel) maybeNotifyForSystemEvent(message twitch.ChatMessage) tea.Cmd {
	if !m.shouldNotifyForSystemEvent(message) {
		return nil
	}
	if message.Channel == "" {
		message.Channel = m.activeChannelName()
	}
	notification, ok := systemNotificationFromMessage(message)
	if !ok {
		return nil
	}
	m.lastSystemNotification = &notification
	if m.services.systemNotifier == nil {
		return nil
	}
	notifier := m.services.systemNotifier
	logger := m.debugLogger
	lifetime := m.lifetimeContext()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(lifetime, twitchRequestTimeout)
		defer cancel()

		err := notifier.Notify(ctx, notification)
		if err == nil {
			return nil
		}
		logger.Log(ctx, "app.notify.failed", slog.String("error", err.Error()))
		if ctx.Err() != nil {
			return nil
		}
		// The bell goes out as raw output so the runtime writes it between
		// frames, never inside one of the renderer's escape sequences.
		return tea.RawMsg{Msg: terminalBell}
	}
}

func (m shellModel) shouldNotifyForSystemEvent(message twitch.ChatMessage) bool {
	if _, ok := systemNotificationFromMessage(message); !ok {
		return false
	}
	if !m.messageTargetsActiveChannel(message) {
		return true
	}
	if !m.terminalFocused {
		return true
	}
	return m.focus != focusChat || m.anyOverlayOpen()
}
