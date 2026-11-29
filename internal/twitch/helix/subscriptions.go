package helix

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/broadcast"
)

const (
	defaultSubscriptionsPageLimit = 1
	maxSubscriptionsPageLimit     = 100
)

// SubscriptionsClient resolves subscriber counts through Twitch Helix
// "Get Broadcaster Subscriptions".
type SubscriptionsClient struct {
	endpoint string
	transport
}

var _ broadcast.SubscriptionLookup = (*SubscriptionsClient)(nil)

// NewSubscriptionsClient creates a SubscriptionLookup backed by Twitch
// Helix HTTP. The returned client performs no network I/O until
// GetBroadcasterSubscriptions is called.
func NewSubscriptionsClient(cfg SubscriptionsClientConfig) *SubscriptionsClient {
	return &SubscriptionsClient{
		endpoint:  endpointOrDefault(cfg.Endpoint, defaultHelixSubscriptionsURL),
		transport: newTransport(cfg),
	}
}

// GetBroadcasterSubscriptions fetches broadcasterID's subscriber count.
// Twitch returns `total`/`points` on every page regardless of how many
// subscriber rows are requested, so limit only bounds the (unused, for
// count purposes) row data and can stay small.
func (c *SubscriptionsClient) GetBroadcasterSubscriptions(ctx context.Context, broadcasterID string, limit int) (broadcast.SubscriptionsPage, error) {
	broadcasterID = strings.TrimSpace(broadcasterID)
	if broadcasterID == "" {
		return broadcast.SubscriptionsPage{}, fmt.Errorf("get Twitch broadcaster subscriptions: missing broadcaster ID")
	}
	if err := ctx.Err(); err != nil {
		return broadcast.SubscriptionsPage{}, err
	}
	limit = clampLimit(limit, defaultSubscriptionsPageLimit, maxSubscriptionsPageLimit)

	endpoint, err := queryURL(c.endpoint, url.Values{
		"broadcaster_id": {broadcasterID},
		"first":          {strconv.Itoa(limit)},
	})
	if err != nil {
		return broadcast.SubscriptionsPage{}, credentialSafeUserError("create Twitch broadcaster subscriptions request", err, c.token())
	}

	decoded, err := getJSON[helixSubscriptionsResponse](ctx, c.transport, endpoint, errorLabels{
		action:   "get Twitch broadcaster subscriptions",
		subject:  "broadcaster subscriptions",
		endpoint: "Get Broadcaster Subscriptions",

		channelAPIReasons: map[int]broadcast.ChannelAPIReason{
			http.StatusUnauthorized: broadcast.ChannelAPIMissingScope,
		},
	})
	if err != nil {
		return broadcast.SubscriptionsPage{}, err
	}

	return broadcast.SubscriptionsPage(decoded), nil
}

type helixSubscriptionsResponse struct {
	Total  int `json:"total"`
	Points int `json:"points"`
}
