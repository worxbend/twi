package app

import (
	"context"
	"log/slog"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
)

// systemNotificationCommand delivers notification off the update loop through
// the configured notification_backend.
func systemNotificationCommand(env shellEnv, notification SystemNotification) tea.Cmd {
	return widget.DeliverSystemNotification(widget.NotificationDelivery{
		Lifetime: env.lifetime,
		Timeout:  twitchRequestTimeout,
		Backend:  env.settings.prefs.NotificationBackend,
		Notifier: env.services.systemNotifier,
		OnError: func(ctx context.Context, err error) {
			env.debugLogger.Log(ctx, debugEventNotifyFailed, slog.Any(debugKeyError, err))
		},
	}, notification)
}
