package eventsub

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
)

// Subscription is one EventSub subscription request for a WebSocket session.
type Subscription struct {
	Type      string
	Version   string
	Condition map[string]string
	SessionID string
}

// Cost is the subscription cost Twitch reports after a create.
type Cost struct {
	Total int
	Max   int
}

// SubscriptionCreator creates one subscription through Twitch Helix. The
// composition root adapts the Helix client to it, so this adapter speaks only
// the WebSocket protocol and never imports helix (ADR 0011).
type SubscriptionCreator interface {
	Create(ctx context.Context, sub Subscription) (Cost, error)
}

// subscribeAll creates every subscription for the session, channel by channel.
// All requests share one ConnectTimeout budget; the first one also has its
// own 10s limit.
func (c *Client) subscribeAll(ctx context.Context, session string) error {
	startup, finish := context.WithTimeout(ctx, c.config.ConnectTimeout)
	defer finish()
	firstSubscription := true
	for _, channel := range c.config.Channels {
		for _, kind := range c.subscriptions(channel) {
			subscriptionCtx := startup
			finishFirst := func() {}
			if firstSubscription {
				subscriptionCtx, finishFirst = context.WithTimeout(startup, 10*time.Second)
				firstSubscription = false
			}
			err := c.subscribe(subscriptionCtx, session, channel, kind)
			finishFirst()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) subscribe(ctx context.Context, session string, channel Channel, kind string) error {
	if kind == "channel.chat.message" {
		if err := sendquota.AcquireConnection(ctx, strings.ToLower(c.config.AccountLogin), "joins", 1); err != nil {
			return err
		}
	}
	cost, err := c.config.Subscriber.Create(ctx, c.subscription(session, channel, kind))
	if err != nil {
		return err
	}
	if cost.Max > 0 && cost.Total > cost.Max {
		return errors.New("EventSub subscription quota exhausted")
	}
	return nil
}

// subscription builds the request for kind. channel.moderate v2 names the
// moderator; every other chat kind names the reading user.
func (c *Client) subscription(session string, channel Channel, kind string) Subscription {
	if kind == "channel.moderate" {
		return Subscription{Type: kind, Version: "2", Condition: map[string]string{"broadcaster_user_id": channel.ID, "moderator_user_id": c.config.UserID}, SessionID: session}
	}
	return Subscription{Type: kind, Version: "1", Condition: map[string]string{"broadcaster_user_id": channel.ID, "user_id": c.config.UserID}, SessionID: session}
}
