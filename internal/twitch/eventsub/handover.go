package eventsub

import (
	"context"
	"errors"
	"net/url"
)

// validateReconnectURL accepts a session_reconnect URL only when it keeps the
// scheme and host of base, the configured endpoint. base has already been
// dialed, so it parses.
func validateReconnectURL(raw, base string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	configured, _ := url.Parse(base)
	if err != nil || endpoint == nil || configured == nil ||
		endpoint.Host != configured.Host || endpoint.Scheme != configured.Scheme ||
		endpoint.User != nil || endpoint.Fragment != "" {
		return nil, errors.New("invalid EventSub reconnect endpoint")
	}
	return endpoint, nil
}

// dialReplacement welcomes the replacement socket and hands it to run. If ctx
// ends first, the socket is closed instead.
func (c *Client) dialReplacement(ctx context.Context, endpoint string, handover chan<- readResult) {
	socket, first, err := c.welcome(ctx, endpoint)
	select {
	case handover <- readResult{socket, first, err}:
	case <-ctx.Done():
		if socket != nil {
			c.closeSocket(socket)
		}
	}
}
