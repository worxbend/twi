package helix

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
)

// NET-018: RequestTimeout used to be read only by SendChatClient. Every other
// adapter ignored it, so a stalled endpoint held the caller until the default
// client's own 15s timeout or the caller's deadline, whichever came first.
func TestRequestTimeoutBoundsEachAttempt(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, ClientConfig) error
	}{
		{name: "read", call: func(ctx context.Context, cfg ClientConfig) error {
			_, err := NewUsersClient(cfg).GetUsers(ctx, broadcast.UserLookupRequest{UserLogins: []string{"example"}})
			return err
		}},
		{name: "write", call: func(ctx context.Context, cfg ClientConfig) error {
			_, err := NewMarkersClient(cfg).CreateStreamMarker(ctx, "12345", "")
			return err
		}},
		{name: "chat send", call: func(ctx context.Context, cfg ClientConfig) error {
			_, err := NewSendChatClient(cfg).Send(ctx, SendChatRequest{BroadcasterID: "1", SenderID: "2", Message: "hi"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The server notices a dropped connection only after the handler
			// reads the body, so a stalled POST handler also waits on release;
			// otherwise server.Close would block on it.
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer server.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()

			err := tt.call(ctx, ClientConfig{Endpoint: server.URL, RequestTimeout: 50 * time.Millisecond})

			if err == nil {
				t.Fatal("call against a stalled endpoint returned nil error")
			}
			if ctx.Err() != nil {
				t.Fatalf("call returned only after the caller's deadline (%v), want the 50ms RequestTimeout to end it", err)
			}
		})
	}
}

// A positive RequestTimeout is the operator's bound. The default client must
// not add a shorter one of its own, or --request-timeout 60s would still stop
// at 15s.
func TestDefaultClientLeavesRequestTimeoutAsTheBound(t *testing.T) {
	if got := newTransport(ClientConfig{RequestTimeout: time.Minute}).httpClient.Timeout; got != 0 {
		t.Fatalf("default client timeout with RequestTimeout set = %v, want 0 (the per-attempt deadline bounds it)", got)
	}
	if got := newTransport(ClientConfig{}).httpClient.Timeout; got != defaultHTTPTimeout {
		t.Fatalf("default client timeout without RequestTimeout = %v, want %v", got, defaultHTTPTimeout)
	}
}
