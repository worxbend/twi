package chatservice

// UnavailableReporter is an optional Reader capability. A partial capture
// excludes the selected channels it lists, whose identity the transport could
// not resolve, instead of waiting for their readiness deadline.
type UnavailableReporter interface {
	UnavailableChannels() []string
}

// TerminalErrorReporter is an optional Reader capability. When the reader's
// event stream closes, a non-nil TerminalError ends the run instead of
// starting a reconnect.
type TerminalErrorReporter interface {
	TerminalError() error
}

// MalformedReporter is an optional Reader capability: the cumulative count of
// notifications the reader skipped because their payload did not parse. The
// service reports increases as EventMalformed, never as an overflow gap:
// nothing was lost to a full buffer, and the reader already sent a notice for
// each skipped notification it could.
type MalformedReporter interface {
	MalformedNotifications() uint64
}
