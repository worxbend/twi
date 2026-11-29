// Package notify delivers notifications outside the terminal, through the
// operating system's desktop notifier.
//
// It is an adapter (ADR 0011, L3): the chat shell decides which events
// notify and what they say, and reaches this package only through its own
// SystemNotifier port, which composition fills.
package notify

// Notification is the text of one desktop notification. Both fields may hold
// remote chat content; Desktop sanitises them before they leave the process.
type Notification struct {
	Title string
	Body  string
}
