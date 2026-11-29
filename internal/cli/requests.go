package cli

import (
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// ReaderRequest is what opening a headless chat reader needs. Data commands
// build it from their flags and the EventSub TUI from its chat options, so no
// caller fabricates another command's options (CLI-020).
type ReaderRequest struct {
	Account        string
	Channels       []string
	ConfigPath     string
	Transport      automation.Transport
	ConnectTimeout time.Duration
	AllowPartial   bool
}

// readerRequest is the reader a data command's flags select.
func (o dataOptions) readerRequest(transport automation.Transport, allowPartial bool) ReaderRequest {
	return ReaderRequest{Account: o.account, Channels: o.channels, ConfigPath: o.configPath, Transport: transport, ConnectTimeout: o.connectTimeout, AllowPartial: allowPartial}
}
