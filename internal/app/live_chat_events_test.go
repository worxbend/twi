package app

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/worxbend/twi/internal/twitch"
)

// TestLiveChatClientRoutesSideChannelEvents pins the LiveChatClient bridge for
// the three side streams. Each drops rather than blocks when its buffer is
// full; ServiceChatSource waits a bounded time on moderation (SHELL-007). These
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

// TestLiveChatClientReportsRecorderFailures pins captureFailure. A recorder
// with Fail gets the error; without it the failure is reported as a
// "connected" state, which can overwrite a failed status (SHELL-005 says not
// to copy this pattern).
func TestLiveChatClientReportsRecorderFailures(t *testing.T) {
	tests := []struct {
		name       string
		recorder   func(*callRecorder) ChatRecorder
		wantStates []string
		wantCalls  []string
	}{
		{
			name:       "recorder with Fail",
			recorder:   func(r *callRecorder) ChatRecorder { return fullRecorder{r} },
			wantStates: []string{"connecting"},
			wantCalls:  []string{"ready:alpha", "fail:boom"},
		},
		{
			name:       "recorder without Fail (SHELL-005)",
			recorder:   func(r *callRecorder) ChatRecorder { return r },
			wantStates: []string{"connecting", "connected|history recording failed: boom"},
			wantCalls:  []string{"ready:alpha"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := newFakeTwitchTransport(4)
				calls := &callRecorder{err: errRecorderBoom}
				client, err := NewLiveChatClientWithOptions(context.Background(), transport, 4, LiveChatClientOptions{Recorder: tt.recorder(calls)})
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()

				transport.emit(twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}})
				synctest.Wait()

				var states []string
				for len(client.ConnectionStates()) > 0 {
					state := <-client.ConnectionStates()
					entry := string(state.Status)
					if state.Err != nil {
						entry += "|" + state.Detail
					}
					states = append(states, entry)
				}
				if !slices.Equal(states, tt.wantStates) || !slices.Equal(calls.recorded(), tt.wantCalls) {
					t.Fatalf("states %q calls %q, want states %q calls %q", states, calls.recorded(), tt.wantStates, tt.wantCalls)
				}
			})
		})
	}
}
