package cli

import (
	"sync"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/runtimeauth"
)

// ReaderRequest is what opening a headless chat reader needs. Data commands
// build it from their flags and the EventSub TUI from its chat options, so no
// caller fabricates another command's options (CLI-020).
//
// Secrets, when not nil, learns the credentials the reader loads and every
// token its refreshes install, before the reader uses them, so the caller's
// debug log and error output can redact them.
//
// Interactive marks the TUI's reader: it reconnects until the user quits,
// where a headless reader gives up after chatservice's default budget and
// its command exits (ADR 0010). Logger, the TUI's debug log, records each
// connection attempt that fails, whose cause the TUI does not show while it
// keeps reconnecting.
//
// Session, when not nil, holds the token manager of the TUI the reader reads
// for: every reader opened with it uses the one manager the first built.
type ReaderRequest struct {
	Account        string
	Channels       []string
	ConfigPath     string
	Transport      automation.Transport
	ConnectTimeout time.Duration
	AllowPartial   bool
	Interactive    bool
	Secrets        credentials.SecretSink
	Logger         debuglog.Logger
	Session        *SessionAuth
}

// SessionAuth holds the one token manager of a chat over a reader. The chat's
// first reader builds it; the readers a reconnect opens and the --allow-send
// delivery (DeliverySettings.Session) use that same manager, so a refresh any
// of them makes is the token all of them use next. Twitch spends a refresh
// token when it rotates it, so a second manager over the same one would fail
// its next refresh (ADR 0010). The zero value holds none.
type SessionAuth struct {
	mu      sync.Mutex
	manager *runtimeauth.Manager
}

// Manager returns the held token manager, first holding the one build
// returns when there is none yet. It is safe for concurrent use.
func (a *SessionAuth) Manager(build func() *runtimeauth.Manager) *runtimeauth.Manager {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.manager == nil {
		a.manager = build()
	}
	return a.manager
}

// held is the token manager a reader built, nil before one has.
func (a *SessionAuth) held() *runtimeauth.Manager {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.manager
}

// dataOptions are the flags every data command shares.
type dataOptions = dataflags.Options

// readerRequest is the reader a data command's flags select.
func readerRequest(o dataOptions, transport automation.Transport, allowPartial bool) ReaderRequest {
	return ReaderRequest{Account: o.Account, Channels: o.Channels, ConfigPath: o.ConfigPath, Transport: transport, ConnectTimeout: o.ConnectTimeout, AllowPartial: allowPartial}
}

// DeliverySettings is what opening a producer delivery needs (CLI-020): Auth
// is user or app, SharedChat (app only) source or all, Rate wait or fail.
// Bootstrap compares them with their constants.
//
// Secrets, when not nil, learns the credentials a user-token delivery loads
// and every token its refreshes install, before the delivery uses them, so
// the caller's debug log and error output can redact them.
//
// Session, when not nil, is the token manager of the live chat the delivery
// sends for, over the same credential resolution: a user-token delivery uses
// it instead of building a second manager over the same refresh token, so a
// refresh either of them makes is the token both use next (ADR 0010).
type DeliverySettings struct {
	Transport                                   automation.Transport
	Auth                                        automation.Authorization
	SenderLogin                                 string
	SharedChat                                  SharedChat
	Rate                                        RateMode
	MinInterval, RequestTimeout, ConnectTimeout time.Duration
	Secrets                                     credentials.SecretSink
	Session                                     *runtimeauth.Manager
}

// deliverySettings is the delivery produce's flags select.
func (o producerOptions) deliverySettings() DeliverySettings {
	return DeliverySettings{Transport: o.transport, Auth: o.authMode, SenderLogin: o.senderLogin, SharedChat: o.sharedChat, Rate: o.rate, MinInterval: o.interval, RequestTimeout: o.timeout, ConnectTimeout: o.ConnectTimeout}
}

// ForSourceOnly is an app-token send's Helix for_source_only: true unless --shared-chat all.
func (s DeliverySettings) ForSourceOnly() *bool {
	if s.Auth != automation.AuthorizationApp {
		return nil
	}
	return new(s.SharedChat != SharedChatAll)
}
