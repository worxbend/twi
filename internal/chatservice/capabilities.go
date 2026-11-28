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
