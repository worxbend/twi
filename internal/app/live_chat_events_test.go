package app

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/worxbend/twi/internal/twitch"
)

// TestLiveChatClientRoutesSideChannelEvents pins the LiveChatClient bridge for
// the three side streams. Each drops rather than blocks when its buffer is
// full; ServiceChatSource blocks on moderation instead (SHELL-007). These
// cases go with LiveChatClient in T-048.
func TestLiveChatClientRoutesSideChannelEvents(t *testing.T) {
	tests := []struct {
		name    string
		event   twitch.Event
		pending func(*LiveChatClient) int
	}{
		{
			name:    "membership",
			event:   twitch.Event{Kind: twitch.EventMembership, Membership: twitch.MembershipEvent{Channel: "alpha", Login: "viewer"}},
			pending: func(c *LiveChatClient) int { return len(c.Memberships()) },
		},
		{
			name:    "moderation",
			event:   twitch.Event{Kind: twitch.EventModeration, Moderation: twitch.ModerationEvent{Channel: "alpha"}},
			pending: func(c *LiveChatClient) int { return len(c.Moderations()) },
		},
		{
			name:    "user state",
			event:   twitch.Event{Kind: twitch.EventUserState, UserState: twitch.UserState{Channel: "alpha"}},
			pending: func(c *LiveChatClient) int { return len(c.UserStates()) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := newFakeTwitchTransport(4)
				client, err := NewLiveChatClient(context.Background(), transport, 1)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()

				transport.emit(tt.event)
				transport.emit(tt.event)
				synctest.Wait()

				if got := tt.pending(client); got != 1 {
					t.Fatalf("%s stream holds %d events after two arrivals with buffer 1, want 1 (second dropped)", tt.name, got)
				}
			})
		})
	}
}
