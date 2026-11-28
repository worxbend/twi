package eventsub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/jsonbody"
)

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
	request := struct {
		Type      string            `json:"type"`
		Version   string            `json:"version"`
		Condition map[string]string `json:"condition"`
		Transport map[string]string `json:"transport"`
	}{kind, "1", map[string]string{"broadcaster_user_id": channel.ID, "user_id": c.config.UserID}, map[string]string{"method": "websocket", "session_id": session}}
	if kind == "channel.moderate" {
		request.Version = "2"
		delete(request.Condition, "user_id")
		request.Condition["moderator_user_id"] = c.config.UserID
	}
	body, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.APIURL, bytes.NewReader(body))
	if err != nil {
		return twitch.NewSafeError("invalid EventSub subscription endpoint", err)
	}
	req.Header.Set("Client-Id", c.config.ClientID)
	req.Header.Set("Authorization", "Bearer "+strings.TrimPrefix(c.config.Token(), "oauth:"))
	req.Header.Set("Content-Type", "application/json")
	response, err := c.config.HTTPClient.Do(req)
	if err != nil {
		return twitch.NewSafeError("EventSub subscription request failed", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		if response.StatusCode == 401 || response.StatusCode == 403 {
			return fmt.Errorf("EventSub authorization denied: %w", twitch.ErrAuthFailed)
		}
		return fmt.Errorf("EventSub subscription returned HTTP %d", response.StatusCode)
	}
	var result struct {
		TotalCost int `json:"total_cost"`
		MaxCost   int `json:"max_total_cost"`
	}
	if err = jsonbody.Decode(response.Body, 1<<20, &result); err != nil {
		return twitch.NewSafeError("invalid EventSub subscription response", err)
	}
	if result.MaxCost > 0 && result.TotalCost > result.MaxCost {
		return errors.New("EventSub subscription quota exhausted")
	}
	return nil
}
