package producer

import (
	"context"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/twitch"
)

type Authorization interface {
	ValidateIfDue(context.Context) error
	Refresh(context.Context) error
	Identity() auth.TokenIdentity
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
