package producer

import (
	"context"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

type Authorization interface {
	ValidateIfDue(context.Context) error
	Refresh(context.Context) error
	Identity() auth.TokenIdentity
}

// Sender delivers one request to Twitch. A failure carries a twitch send
// class (ErrSendRejected, ErrSendForbidden, ErrAuthFailed); an unclassified
// failure is an unknown outcome.
type Sender interface {
	Send(context.Context, Request) (Acknowledgement, error)
}

// Resolver returns the broadcaster user ID of a channel login.
type Resolver interface {
	Resolve(ctx context.Context, login string) (string, error)
}

// Quota grants one send permit for account in channel at role. A refusal
// that waiting would lift wraps sendquota.ErrLimited.
type Quota interface {
	PermitRole(ctx context.Context, account, channel string, role sendquota.Role) error
}

// RoleProof reports whether the sender moderates broadcasterID. It must query
// current server role state, never a cached or self-reported role.
type RoleProof interface {
	ModeratorProof(ctx context.Context, broadcasterID string) (bool, error)
}

type Request struct {
	BroadcasterID, SenderID, Text, Reply string
	Channel                              twitch.Channel
	Action                               bool
}
type Acknowledgement struct {
	MessageID   string
	Sent        bool
	DropReason  *automation.DropReason
	Unconfirmed bool
}
