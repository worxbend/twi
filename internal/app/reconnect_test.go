package app

import (
	"context"
	"errors"
	"testing"

	"github.com/worxbend/twi/internal/config"
)

func TestCompleteReconnectOutcomes(t *testing.T) {
	const unavailable = "manual reconnect unavailable for this chat source"
	for _, tt := range []struct {
		name       string
		previous   ConnectionStatus
		err        error
		wantStatus ConnectionStatus
		wantDetail string
	}{
		{"success", ConnectionConnected, nil, ConnectionConnecting, "manual reconnect started; waiting for Twitch IRC"},
		{"unavailable keeps the previous status", ConnectionConnected, ErrReconnectUnavailable, ConnectionConnected, unavailable},
		{"unavailable without a previous status", "", ErrReconnectUnavailable, ConnectionDisconnected, unavailable},
		{"already in progress", ConnectionConnected, ErrReconnectInProgress, ConnectionReconnecting, "manual reconnect already in progress"},
		{"canceled", ConnectionConnected, context.Canceled, ConnectionDisconnected, "manual reconnect canceled; retry with ctrl+r"},
		{
			"generic failure", ConnectionConnected, errors.New("dial tcp: connection refused"),
			ConnectionFailed, "manual reconnect failed: dial tcp: connection refused; retry with ctrl+r",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.channel("example").status = ConnectionState{Status: tt.previous, Detail: "previous detail"}

			h.send(reconnectCompletedMsg{channel: "example", err: tt.err})

			got := h.status()
			if got.Status != tt.wantStatus {
				t.Errorf("Status = %q, want %q", got.Status, tt.wantStatus)
			}
			if got.Detail != tt.wantDetail {
				t.Errorf("Detail = %q, want %q", got.Detail, tt.wantDetail)
			}
			if got.Channel != "example" {
				t.Errorf("Channel = %q, want %q", got.Channel, "example")
			}
			if !errors.Is(got.Err, tt.err) {
				t.Errorf("Err = %v, want %v", got.Err, tt.err)
			}
			if got.At.IsZero() {
				t.Error("At is zero, want the completion time")
			}
		})
	}
}
