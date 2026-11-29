package app

import (
	"context"
	"log/slog"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/debuglog"
)

const terminalBell = "\a"

// SystemNotifier delivers focus-aware notifications for non-chat Twitch events.
type SystemNotifier interface {
	Notify(context.Context, SystemNotification) error
}

// SystemNotification is the app-level notification payload for a normalized
// Twitch system event.
type SystemNotification struct {
	Title   string
	Body    string
	Channel string
	EventID string
}

// systemNotificationCommand delivers notification off the update loop. A
// nil notifier delivers nothing. When the notifier fails while the shell is
// still running, the command rings the terminal bell instead.
func systemNotificationCommand(lifetime context.Context, notifier SystemNotifier, logger debuglog.Logger, notification SystemNotification) tea.Cmd {
	if notifier == nil {
		return nil
	}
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
