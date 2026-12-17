package helix

import (
	"context"
	"fmt"
	"net/http"

	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/jsonbody"
)

// EventSubSubscription is one EventSub subscription bound to a WebSocket
// session.
type EventSubSubscription struct {
	Type      string
	Version   string
	Condition map[string]string
	SessionID string
}

// EventSubCost is the subscription cost Twitch reports after a create.
type EventSubCost struct {
	Total int
	Max   int
}

// EventSubSubscriptionsClient creates EventSub subscriptions through Twitch
// Helix "Create EventSub Subscription".
type EventSubSubscriptionsClient struct {
	transport
	endpoint string
}

// NewEventSubSubscriptionsClient performs no network I/O until Create.
func NewEventSubSubscriptionsClient(cfg ClientConfig) *EventSubSubscriptionsClient {
	return &EventSubSubscriptionsClient{transport: newTransport(cfg), endpoint: endpointOrDefault(cfg.Endpoint, defaultHelixEventSubSubscriptionsURL)}
}

var eventSubCreateLabels = writeLabels{
	encodeAction: "encode EventSub subscription request",
	createAction: "create EventSub subscription request",
	decodeAction: "decode EventSub subscription response",
	errorLabels:  errorLabels{action: "create EventSub subscription", endpoint: "Create EventSub Subscription"},
}

type eventSubCreateRequest struct {
	Type      string            `json:"type"`
	Version   string            `json:"version"`
	Condition map[string]string `json:"condition"`
	Transport eventSubTransport `json:"transport"`
}

type eventSubTransport struct {
	Method    string `json:"method"`
	SessionID string `json:"session_id"`
}

type eventSubCreateResponse struct {
	TotalCost int `json:"total_cost"`
	MaxCost   int `json:"max_total_cost"`
}

// Create sends one subscription request and never retries it. Twitch answers
// a created subscription with 202 Accepted, so any other status is a failure;
// 401 and 403 also match twitch.ErrAuthFailed.
func (c *EventSubSubscriptionsClient) Create(ctx context.Context, sub EventSubSubscription) (EventSubCost, error) {
	ctx, cancel := c.attemptContext(ctx)
	defer cancel()
	request := eventSubCreateRequest{Type: sub.Type, Version: sub.Version, Condition: sub.Condition, Transport: eventSubTransport{Method: "websocket", SessionID: sub.SessionID}}
	resp, err := c.doJSON(ctx, writeRequest{method: http.MethodPost, endpoint: c.endpoint, body: request}, eventSubCreateLabels)
	if err != nil {
		return EventSubCost{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return EventSubCost{}, c.createFailure(resp)
	}
	var decoded eventSubCreateResponse
	if err := jsonbody.Decode(resp.Body, maxResponseBodySize, &decoded); err != nil {
		return EventSubCost{}, credentialSafeSecretsError(eventSubCreateLabels.decodeAction, err, requestAuthSecrets(c.token(), resp.Request)...)
	}
	return EventSubCost{Total: decoded.TotalCost, Max: decoded.MaxCost}, nil
}

func (c *EventSubSubscriptionsClient) createFailure(resp *http.Response) error {
	failure := c.responseError(resp, eventSubCreateLabels.errorLabels)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w: %w", failure, twitch.ErrAuthFailed)
	}
	return failure
}
