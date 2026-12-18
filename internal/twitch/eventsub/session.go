package eventsub

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/coder/websocket"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	// maxFrameBytes caps one WebSocket frame read from Twitch.
	maxFrameBytes = 1 << 20
	// minKeepaliveSeconds and maxKeepaliveSeconds bound Twitch's EventSub
	// keepalive_timeout_seconds so an adversarial or malformed value cannot
	// overflow time.Duration or stall disconnect detection indefinitely.
	minKeepaliveSeconds = 10
	maxKeepaliveSeconds = 600
)

type envelope struct {
	Metadata struct {
		ID           string    `json:"message_id"`
		Type         string    `json:"message_type"`
		At           time.Time `json:"message_timestamp"`
		Subscription string    `json:"subscription_type"`
	} `json:"metadata"`
	Payload struct {
		Session struct {
			ID        string `json:"id"`
			Keepalive int    `json:"keepalive_timeout_seconds"`
			Reconnect string `json:"reconnect_url"`
		} `json:"session"`
		Subscription struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"subscription"`
		Event json.RawMessage `json:"event"`
	} `json:"payload"`
}

func (c *Client) welcome(ctx context.Context, endpoint string) (*websocket.Conn, envelope, error) {
	bounded, cancel := context.WithTimeout(ctx, c.config.ConnectTimeout)
	defer cancel()
	conn, _, err := websocket.Dial(bounded, endpoint, &websocket.DialOptions{HTTPClient: c.config.HTTPClient})
	if err != nil {
		if ctx.Err() != nil {
			return nil, envelope{}, ctx.Err()
		}
		if errors.Is(err, websocket.ErrBadStatus) {
			return nil, envelope{}, twitch.NewSafeError("EventSub WebSocket handshake rejected", err)
		}
		return nil, envelope{}, twitch.NewSafeError("EventSub WebSocket connection failed", err)
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = conn.CloseNow()
		return nil, envelope{}, context.Canceled
	}
	c.sockets[conn] = struct{}{}
	c.mu.Unlock()
	conn.SetReadLimit(maxFrameBytes)
	_, data, err := conn.Read(bounded)
	var frame envelope
	if err == nil {
		err = json.Unmarshal(data, &frame)
	}
	if err != nil || frame.Metadata.Type != "session_welcome" || frame.Payload.Session.ID == "" {
		c.closeSocket(conn)
		if ctx.Err() != nil {
			return nil, envelope{}, ctx.Err()
		}
		if err != nil {
			return nil, envelope{}, twitch.NewSafeError("EventSub welcome missing or invalid", err)
		}
		return nil, envelope{}, errors.New("EventSub welcome missing or invalid")
	}
	return conn, frame, nil
}

type readResult struct {
	conn  *websocket.Conn
	frame envelope
	err   error
}

// keepaliveReadTimeout clamps keepalive to [10, 600] seconds before adding
// one second of grace and converting to a duration.
func keepaliveReadTimeout(keepalive int) time.Duration {
	clamped := min(max(keepalive, minKeepaliveSeconds), maxKeepaliveSeconds)
	return time.Duration(clamped+1) * time.Second
}

// readFrames forwards every frame of one socket to out until a read or decode
// fails or ctx ends. The failing result is forwarded too. Each read waits for
// the clamped session keepalive ([10, 600]s) plus one second.
func readFrames(ctx context.Context, socket *websocket.Conn, keepalive int, out chan<- readResult) {
	timeout := keepaliveReadTimeout(keepalive)
	for {
		readCtx, cancel := context.WithTimeout(ctx, timeout)
		_, data, err := socket.Read(readCtx)
		cancel()
		var frame envelope
		if err == nil {
			err = json.Unmarshal(data, &frame)
		}
		select {
		case out <- readResult{socket, frame, err}:
		case <-ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}
