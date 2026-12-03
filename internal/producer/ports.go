package producer

import (
	"context"
	"errors"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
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

// Role is the pacing privilege the sender holds in one channel. The zero
// value is not a role; RoleNormal is no privilege.
type Role string

const (
	RoleNormal      Role = "normal"
	RoleBroadcaster Role = "broadcaster"
	RoleModerator   Role = "moderator"
)

// ErrLimited is a fail-fast quota refusal that waiting would lift. The quota
// adapter maps its own limit error onto this sentinel.
var ErrLimited = errors.New("local Twitch send quota exhausted")

// Quota grants one send permit for account in channel at role. A refusal
// that waiting would lift matches ErrLimited.
type Quota interface {
	PermitRole(ctx context.Context, account, channel string, role Role) error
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
