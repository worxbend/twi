package irc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/twitch"
)

// The roster's JOIN/PART tracking only works if twi actually asks Twitch for
// the membership capability. The library default includes it, but twi sets
// Capabilities explicitly, so an override that drops membership would
// silently disable chat presence.
func TestIRCClientRequestsMembershipCapability(t *testing.T) {
	t.Parallel()
	client, err := NewClient(Config{Username: "user", OAuthToken: "oauth:token", Channels: []string{"alpha"}})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	real, ok := client.currentClient().(*managedSession)
	if !ok {
		t.Fatalf("default session is %T, want *managedSession", client.currentClient())
	}

	want := map[string]bool{
		gempir.TagsCapability:       false,
		gempir.CommandsCapability:   false,
		gempir.MembershipCapability: false,
	}
	for _, capability := range real.Capabilities {
		if _, known := want[capability]; known {
			want[capability] = true
		}
	}
	for capability, requested := range want {
		if !requested {
			t.Errorf("capability %q not requested; got %v", capability, real.Capabilities)
		}
	}
}

// TestNormalizeChannelTrimsWhitespaceBeforeTheHash is a regression test for a
// channel name with leading whitespace keeping its "#".
//
// The trims used to run innermost-first, so TrimPrefix inspected a string that
// still began with a space, found no "#", and left it in place. " #foo" then
// normalized to "#foo" while the UI recorded the same channel as "foo", and
// the two never matched again.
func TestNormalizeChannelTrimsWhitespaceBeforeTheHash(t *testing.T) {
	tests := map[string]string{
		"#Foo":     "foo",
		" #Foo":    "foo",
		"\t#foo\n": "foo",
		" Foo ":    "foo",
		"foo":      "foo",
		"":         "",
		"#":        "",
	}
	for in, want := range tests {
		if got := normalizeChannel(in); got != want {
			t.Errorf("normalizeChannel(%q) = %q, want %q", in, got, want)
		}
	}
}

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

// TestConnectDisconnectsSessionThatRegistersAfterClose covers the dial window
// between the connect loop's done-check and registration. A Close landing
// there finds no open session to disconnect -- gempir reports "connection is
// not open" and Close treats that as success -- so without the OnConnect
// guard the session would finish connecting and stay open with no reference
// able to close it.
func TestConnectDisconnectsSessionThatRegistersAfterClose(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{onConnectGate: make(chan struct{})}
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil }, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}, sessionFactory: fixedSession(session), reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}

	deadline := time.After(time.Second)
	for session.connectCalls() == 0 {
		select {
		case <-deadline:
			t.Fatal("session Connect was not called")
		default:
			time.Sleep(time.Millisecond)
		}
	}

	// The session is mid-dial: Close's Disconnect finds nothing open.
	if err := client.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	if got := session.disconnectCalls(); got != 1 {
		t.Fatalf("disconnects after Close = %d, want 1", got)
	}

	// Registration completes after Close; the guard must tear the session
	// down rather than leave it connected.
	close(session.onConnectGate)

	drained := false
	for !drained {
		select {
		case _, ok := <-events:
			drained = !ok
		case <-time.After(time.Second):
			t.Fatal("events channel did not close")
		}
	}
	if got := session.disconnectCalls(); got != 2 {
		t.Fatalf("disconnects after late registration = %d, want 2: Close's own plus the registration guard", got)
	}
}

func TestIRCPeriodicAuthFailureClosesSession(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	session.holdOpen()
	client, err := NewClient(Config{Username: "reader", OAuthToken: "oauth:secret", ValidationInterval: time.Millisecond, ValidateOAuth: func(context.Context) error { return errors.New("revoked token") }, sessionFactory: fixedSession(session), reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	failed := false
	for {
		select {
		case event, open := <-events:
			if !open {
				if !failed {
					t.Fatal("auth failure was not reported")
				}
				return
			}
			if event.Kind == twitch.EventError {
				failed = true
			}
		case <-ctx.Done():
			t.Fatal("auth maintenance did not close session")
		}
	}
}
