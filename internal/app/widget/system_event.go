package widget

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/termtext"
)

// TerminalBell is written through Bubble Tea's raw output when the desktop
// notifier fails, so the runtime emits it between frames.
const TerminalBell = "\a"

// SystemNotifier delivers focus-aware notifications for non-chat Twitch events.
type SystemNotifier interface {
	Notify(context.Context, SystemNotification) error
}

// SystemNotifierAvailability optionally reports whether an OS desktop notifier
// is available in the current environment.
type SystemNotifierAvailability interface {
	Available() bool
}

// SystemNotification is the app-level notification payload for a normalized
// Twitch system event.
type SystemNotification struct {
	Title   string
	Body    string
	Channel string
	EventID string
}

// NotificationDelivery configures DeliverSystemNotification.
type NotificationDelivery struct {
	Lifetime context.Context
	Timeout  time.Duration
	Backend  config.NotificationBackend
	Notifier SystemNotifier
	OnError  func(context.Context, error)
}

// TerminalNotificationCommand builds a sanitised, redacted Bubble Tea
// terminal-escape notification command prefixed with "twi: ".
func TerminalNotificationCommand(notification SystemNotification) tea.Cmd {
	title, body := secret.TerminalNotificationPayload(notification.Title, notification.Body, termtext.Truncate)
	return tea.Notify(title, body)
}

// DeliverSystemNotification delivers notification off the update loop using
// the configured notification_backend ("desktop", "terminal", or "auto").
func DeliverSystemNotification(delivery NotificationDelivery, notification SystemNotification) tea.Cmd {
	switch config.NormalizeNotificationBackend(string(delivery.Backend)) {
	case config.NotificationBackendTerminal:
		return TerminalNotificationCommand(notification)
	case config.NotificationBackendAuto:
		if !systemNotifierAvailable(delivery.Notifier) {
			return TerminalNotificationCommand(notification)
		}
		return deliverDesktopSystemNotification(delivery, notification, true)
	default:
		if delivery.Notifier == nil {
			return nil
		}
		return deliverDesktopSystemNotification(delivery, notification, false)
	}
}

func deliverDesktopSystemNotification(delivery NotificationDelivery, notification SystemNotification, fallbackTerminal bool) tea.Cmd {
	return func() tea.Msg {
		lifetime := delivery.Lifetime
		if lifetime == nil {
			lifetime = context.Background()
		}
		ctx, cancel := context.WithTimeout(lifetime, delivery.Timeout)
		defer cancel()
		if err := delivery.Notifier.Notify(ctx, notification); err == nil {
			return nil
		} else if delivery.OnError != nil {
			delivery.OnError(ctx, err)
		}
		if ctx.Err() != nil {
			return nil
		}
		if fallbackTerminal {
			return TerminalNotificationCommand(notification)()
		}
		return tea.RawMsg{Msg: TerminalBell}
	}
}

func systemNotifierAvailable(notifier SystemNotifier) bool {
	if notifier == nil {
		return false
	}
	if avail, ok := notifier.(SystemNotifierAvailability); ok {
		return avail.Available()
	}
	return true
}
