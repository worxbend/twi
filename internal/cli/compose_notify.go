package cli

import (
	"context"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/notify"
)

// desktopSystemNotifier fills the chat shell's SystemNotifier port with OS
// desktop notifications.
type desktopSystemNotifier struct {
	desktop notify.Desktop
}

func (n desktopSystemNotifier) Notify(ctx context.Context, notification app.SystemNotification) error {
	return n.desktop.Notify(ctx, notify.Notification{Title: notification.Title, Body: notification.Body})
}

// withNotifier gives the chat shell the dependencies' system notifier unless
// the caller already chose one.
func (d chatDeps) withNotifier(opts app.ClientOptions) app.ClientOptions {
	if opts.SystemNotifier == nil {
		opts.SystemNotifier = d.notifier
	}
	return opts
}
