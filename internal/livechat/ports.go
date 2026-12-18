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

// The interfaces below are optional Source capabilities. The UI discovers
// each by type assertion, so every source declares the ones it implements
// with a compile-time check next to its type: a renamed method would
// otherwise switch a capability off silently.

// MembershipSource is an optional Source capability: a transport that can
// observe Twitch's twitch.tv/membership JOIN/PART stream exposes it here so
// the model can track chat presence. It is deliberately kept off Source
// because membership is best-effort - Twitch batches, delays, and eventually
// stops sending it for large channels - so every consumer must already cope
// with a transport that never reports any membership at all.
type MembershipSource interface {
	Memberships() <-chan twitch.MembershipEvent
}

// ChannelJoiner is an optional Source capability: a transport that can
// join and part channels after connecting exposes it here, so channels
// opened from the /channels picker start receiving messages without a
// reconnect. Transports without it (the mock source, fakes) still work - the
// model simply tracks the channel locally.
type ChannelJoiner interface {
	JoinChannel(ctx context.Context, channel string) error
	PartChannel(ctx context.Context, channel string) error
}

// UserStateSource is an optional Source capability exposing Twitch
// USERSTATE for the authenticated user.
//
// It matters because Twitch never echoes a user's own PRIVMSG back to them:
// twi renders its own sent messages from a local echo, and USERSTATE is the
// only place that echo can learn the sender's badges from.
type UserStateSource interface {
	UserStates() <-chan twitch.UserState
}

// MessageDropCounter is an optional Source capability reporting how many
// chat messages were discarded because the UI could not keep up.
//
// Transports drop rather than block, because blocking the emitter stalls the
// goroutine that answers Twitch's keepalives and costs the whole connection.
// That trade is only acceptable if the loss is visible, which is what this
// interface is for.
type MessageDropCounter interface {
	DroppedMessages() uint64
}

// MalformedNotificationCounter is an optional Source capability reporting
// how many Twitch notifications the transport skipped because their payload
// did not parse. It is kept apart from MessageDropCounter: nothing overflowed,
// so it is not a drop and records no capture gap.
type MalformedNotificationCounter interface {
	MalformedNotifications() uint64
}

// ModerationSource is an optional Source capability exposing moderation
// actions: deletions, timeouts, bans, and chat clears.
//
// It is deliberately not folded into the message stream. A moderation action
// is an instruction to remove text that is already on screen, so rendering it
// as another chat message puts the removed text back in front of the viewer -
// on a terminal that is frequently on stream. Consumers apply these to
// messages they already hold instead.
type ModerationSource interface {
	Moderations() <-chan twitch.ModerationEvent
}

// Reconnector is an optional Source capability: a source that can replace
// its connection on demand, for a manual reconnect. Reconnect fails with
// ErrReconnectInProgress while another runs and ErrClosed once the source
// is closed.
type Reconnector interface {
	Reconnect(context.Context) error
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
