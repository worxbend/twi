package irc

import (
	"context"
	"fmt"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/twitch"
)

// TestEmitDropsOldestEventWhenTheConsumerFallsBehind covers the drop policy
// that keeps the connection alive under load.
//
// The underlying library answers Twitch's PING from the same goroutine that
// delivers messages. If emit ever blocked on a full channel, that goroutine
// would stall, the PING would go unanswered, and Twitch would close the
// connection -- so a busy channel with a slow consumer would drop the session
// rather than a few lines. emit therefore discards the oldest buffered event
// to make room, and counts what it discarded so the UI can say so.
//
// Neither half of that was covered: the drop, nor the counter.
func TestEmitDropsOldestEventWhenTheConsumerFallsBehind(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	// Hold the connection open for the test: a session whose Connect
	// returns immediately makes the client close the event channel while
	// this test is still delivering into it.
	session.holdOpen()

	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:        "viewer",
		OAuthToken:      "oauth:token",
		Channels:        []string{"example"},
		Buffer:          2,
		sessionFactory:  fixedSession(session),
		reserveChannels: tempChannelLeases(t),
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// The client emits a connection event from its connect goroutine as soon
	// as the session registers. Take that first, so what follows is measured
	// against an empty buffer instead of racing that emit.
	select {
	case event := <-events:
		if event.Kind != twitch.EventConnection {
			t.Fatalf("first event = %v, want the connection event", event.Kind)
		}
	case <-time.After(time.Second):
		t.Fatal("no connection event was emitted")
	}

	// Nothing reads events, so the buffer fills and then overflows.
	const sent = 8
	for i := range sent {
		session.deliverPrivateMessage(gempir.PrivateMessage{
			ID:      fmt.Sprintf("m%d", i),
			Channel: "example",
			Message: "hello",
			User:    gempir.User{Name: "chatter"},
		})
	}

	if got := client.DroppedEvents(); got == 0 {
		t.Fatal("DroppedEvents() = 0 after overflowing the buffer, want the discarded events counted")
	}
	// The counter must reflect the overflow rather than every event.
	if got := client.DroppedEvents(); got >= sent {
		t.Errorf("DroppedEvents() = %d, want fewer than the %d sent: buffered events must not be counted as dropped", got, sent)
	}
	// The newest event survives: emit discards the oldest to make room.
	drained := make([]twitch.Event, 0, 2)
	for len(drained) < 2 {
		select {
		case event := <-events:
			drained = append(drained, event)
		case <-time.After(time.Second):
			t.Fatalf("only drained %d events, want the buffer to still hold 2", len(drained))
		}
	}
	newest := drained[len(drained)-1]
	if newest.Message.ID != fmt.Sprintf("m%d", sent-1) {
		t.Errorf("newest buffered event = %q, want the most recent message m%d", newest.Message.ID, sent-1)
	}
}

// TestEmitDoesNotDropWhenTheConsumerKeepsUp is the negative case: a counter
// that always incremented would pass the test above.
func TestEmitDoesNotDropWhenTheConsumerKeepsUp(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	// Hold the connection open for the test: a session whose Connect
	// returns immediately makes the client close the event channel while
	// this test is still delivering into it.
	session.holdOpen()

	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:        "viewer",
		OAuthToken:      "oauth:token",
		Channels:        []string{"example"},
		Buffer:          8,
		sessionFactory:  fixedSession(session),
		reserveChannels: tempChannelLeases(t),
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// The client emits a connection event from its connect goroutine as soon
	// as the session registers. Take that first, so what follows is measured
	// against an empty buffer instead of racing that emit.
	select {
	case event := <-events:
		if event.Kind != twitch.EventConnection {
			t.Fatalf("first event = %v, want the connection event", event.Kind)
		}
	case <-time.After(time.Second):
		t.Fatal("no connection event was emitted")
	}

	for i := range 4 {
		session.deliverPrivateMessage(gempir.PrivateMessage{
			ID:      fmt.Sprintf("m%d", i),
			Channel: "example",
			Message: "hello",
			User:    gempir.User{Name: "chatter"},
		})
		select {
		case <-events:
		case <-time.After(time.Second):
			t.Fatal("event was not delivered to a consumer that is keeping up")
		}
	}
	if got := client.DroppedEvents(); got != 0 {
		t.Errorf("DroppedEvents() = %d, want 0 when the consumer keeps up", got)
	}
}
