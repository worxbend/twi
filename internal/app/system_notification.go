package app

import "context"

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
