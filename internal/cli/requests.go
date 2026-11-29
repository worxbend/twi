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

// DeliverySettings is what opening a producer delivery needs (CLI-020): Auth
// is user or app, SharedChat (app only) source or all, Rate wait or fail.
type DeliverySettings struct {
	Transport                                   automation.Transport
	Auth, SenderLogin, SharedChat, Rate         string
	MinInterval, RequestTimeout, ConnectTimeout time.Duration
}

// deliverySettings is the delivery produce's flags select.
func (o producerOptions) deliverySettings() DeliverySettings {
	return DeliverySettings{Transport: o.transport, Auth: o.authMode, SenderLogin: o.senderLogin, SharedChat: o.sharedChat, Rate: o.rate, MinInterval: o.interval, RequestTimeout: o.timeout, ConnectTimeout: o.connectTimeout}
}

// forSourceOnly is an app-token send's Helix for_source_only: true unless --shared-chat all.
func (s DeliverySettings) forSourceOnly() *bool {
	if s.Auth != "app" {
		return nil
	}
	return new(s.SharedChat != "all")
}
