package eventsub

import (
	"context"
	"errors"
	"strings"
	"sync"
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

// subscribeWorkers bounds concurrent creates. At 42 channels a session needs
// 294 of them, and one at a time they can outlast ConnectTimeout (NET-026).
const subscribeWorkers = 4

type subscribeJob struct {
	channel Channel
	kind    string
}

// subscribeAll creates every subscription for the session. All requests share
// one ConnectTimeout budget. The first runs alone with its own 10s limit, so a
// rejected token fails once; the rest run on subscribeWorkers workers.
func (c *Client) subscribeAll(ctx context.Context, session string) error {
	startup, finish := context.WithTimeout(ctx, c.config.ConnectTimeout)
	defer finish()
	var jobs []subscribeJob
	for _, channel := range c.config.Channels {
		for _, kind := range c.subscriptions(channel) {
			jobs = append(jobs, subscribeJob{channel: channel, kind: kind})
		}
	}
	first, finishFirst := context.WithTimeout(startup, 10*time.Second)
	err := c.subscribe(first, session, jobs[0].channel, jobs[0].kind)
	finishFirst()
	if err != nil {
		return err
	}
	return c.subscribeConcurrently(startup, session, jobs[1:])
}

// subscribeConcurrently runs jobs on subscribeWorkers workers and returns the
// first failure, which stops the remaining jobs.
func (c *Client) subscribeConcurrently(ctx context.Context, session string, jobs []subscribeJob) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	queue := make(chan subscribeJob)
	var workers sync.WaitGroup
	for range subscribeWorkers {
		workers.Go(func() {
			for job := range queue {
				if err := c.subscribe(ctx, session, job.channel, job.kind); err != nil {
					cancel(err)
				}
			}
		})
	}
feed:
	for _, job := range jobs {
		select {
		case queue <- job:
		case <-ctx.Done():
			break feed
		}
	}
	close(queue)
	workers.Wait()
	return context.Cause(ctx)
}

func (c *Client) subscribe(ctx context.Context, session string, channel Channel, kind string) error {
	if kind == "channel.chat.message" {
		if err := c.acquirePermit(ctx, strings.ToLower(c.config.AccountLogin), sendquota.ConnectionJoins, 1); err != nil {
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
