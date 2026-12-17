package livechat

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

// Source is the app-facing read capability. Local history attachments can
// display chat without implementing or claiming any outbound send capability.
type Source interface {
	Messages() <-chan twitch.ChatMessage
	ConnectionStates() <-chan ConnectionState
	Close() error
}

// Sender is an optional capability for acknowledged outbound requests.
type Sender interface {
	Send(context.Context, SendRequest) (SendResult, error)
}

// ChatTransportFactory creates a fresh Twitch chat transport for a live
// chat session. It is called once for initial connection and again for each
// manual reconnect restart.
type ChatTransportFactory func(context.Context) (twitch.ChatClient, error)

// ConnectionState is one change of a source's connection status, for one
// channel when Channel is set.
type ConnectionState struct {
	Status  ConnectionStatus
	Channel string
	Detail  string
	Err     error
	At      time.Time
}

// ConnectionStatus is the phase a ConnectionState reports.
type ConnectionStatus string

const (
	ConnectionConnecting   ConnectionStatus = "connecting"
	ConnectionConnected    ConnectionStatus = "connected"
	ConnectionReconnecting ConnectionStatus = "reconnecting"
	ConnectionDisconnected ConnectionStatus = "disconnected"
	ConnectionClosed       ConnectionStatus = "closed"
	ConnectionFailed       ConnectionStatus = "failed"
)

// SendRequest is one outbound chat message; Action sends it as /me.
type SendRequest struct {
	Channel          string
	Text             string
	ReplyToMessageID string
	Action           bool
}

// SendResult is what a Sender learned about one send. Only a non-zero
// AcceptedAt means Twitch accepted it; RateLimited means it was refused for
// going too fast, so a later retry may succeed.
type SendResult struct {
	// QueuedAt marks an unconfirmed IRC enqueue, never server acceptance.
	QueuedAt    time.Time
	MessageID   string
	AcceptedAt  time.Time
	Detail      string
	RateLimited bool
	RetryAfter  time.Duration
}
