package cli

import (
	"context"
	"io"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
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

// withDesktopNotifier gives the chat shell desktop notifications unless the
// caller already chose a notifier.
func withDesktopNotifier(opts app.ClientOptions) app.ClientOptions {
	if opts.SystemNotifier == nil {
		opts.SystemNotifier = desktopSystemNotifier{}
	}
	return opts
}

func runClientWithDesktopNotifier(w io.Writer, cfg config.Config, source livechat.Source, opts app.ClientOptions) error {
	return app.RunClientWithOptions(w, cfg, source, withDesktopNotifier(opts))
}
