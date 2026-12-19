package secret

import "strings"

const (
	// NotificationTitleCells and NotificationBodyCells bound notification text,
	// measured in terminal cells so OS desktop notifiers and terminal-escape
	// notifications truncate to the same limits.
	NotificationTitleCells = 96
	NotificationBodyCells  = 320

	// TerminalNotificationPrefix starts every terminal-escape notification
	// payload so untrusted chat text can never begin with "<digit>;" and
	// trigger ConEmu or Windows Terminal OSC 9 control actions.
	TerminalNotificationPrefix = "twi: "
)

// notificationRedactor hides credential-shaped text in notification payloads:
// notification text is remote chat content, and it leaves the process for the
// OS notifier or the terminal emulator.
var notificationRedactor = NewRedactor()

// SanitizeNotificationText prepares remote text for an OS or terminal
// notification: it strips terminal controls, invalid UTF-8, bidi
// overrides/isolates, and line/paragraph separators (via textsafe.Display),
// redacts credential-shaped values, collapses whitespace runs to single
// spaces, and shortens value with truncate(value, cells) when truncate is
// non-nil and cells is positive.
func SanitizeNotificationText(value string, cells int, truncate func(string, int) string) string {
	value = notificationRedactor.RedactDisplay(value)
	value = strings.Join(strings.Fields(value), " ")
	if truncate != nil && cells > 0 {
		return truncate(value, cells)
	}
	return value
}

// SanitizeNotification cleans a notification title and body through
// SanitizeNotificationText with NotificationTitleCells and
// NotificationBodyCells. Both the OS desktop notifier and the terminal-escape
// notification path call this helper so they emit the same redacted text.
func SanitizeNotification(title, body string, truncate func(string, int) string) (string, string) {
	return SanitizeNotificationText(title, NotificationTitleCells, truncate),
		SanitizeNotificationText(body, NotificationBodyCells, truncate)
}

// TerminalNotificationPayload prepares a notification title and body for a
// terminal-escape notification (OSC 9 / 777 / 99). Both fields pass through
// SanitizeNotification, and the returned title always begins with
// TerminalNotificationPrefix ("twi: ").
func TerminalNotificationPayload(title, body string, truncate func(string, int) string) (string, string) {
	title, body = SanitizeNotification(title, body, truncate)
	if title == "" {
		if body == "" {
			return TerminalNotificationPrefix + "notification", ""
		}
		return TerminalNotificationPrefix + body, ""
	}
	return TerminalNotificationPrefix + title, body
}
