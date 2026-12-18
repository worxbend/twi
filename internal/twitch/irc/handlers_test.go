package irc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/twitch"
)

// TestDispatchEmitsOnlyMessagesTwiModels pins NET-007's move of the drop
// decision from the session's type switch to Client.dispatch: the session now
// forwards every message, and WHISPER, NAMES and GLOBALUSERSTATE must still
// never reach the event stream, while the rest are normalized.
func TestDispatchEmitsOnlyMessagesTwiModels(t *testing.T) {
	now := time.Date(2026, 7, 2, 10, 30, 0, 0, time.UTC)
	for _, tt := range []struct {
		name string
		raw  string
		want []twitch.EventKind
	}{
		{"whisper", "@user-id=2 :person!person@person.tmi.twitch.tv WHISPER viewer :hi", nil},
		{"names", ":viewer.tmi.twitch.tv 353 viewer = #alpha :person", nil},
		{"global user state", "@user-id=1 :tmi.twitch.tv GLOBALUSERSTATE", nil},
		{"private", "@id=m1;user-id=2;room-id=1 :person!person@person.tmi.twitch.tv PRIVMSG #alpha :hello", []twitch.EventKind{twitch.EventMessage}},
		{"join", ":person!person@person.tmi.twitch.tv JOIN #alpha", []twitch.EventKind{twitch.EventMembership}},
		{"raw", ":tmi.twitch.tv 372 viewer :motd", []twitch.EventKind{twitch.EventRaw}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := &Client{now: func() time.Time { return now }, logger: noDebugLog{}}
			var got []twitch.EventKind
			client.dispatch(nil, func(event twitch.Event) { got = append(got, event.Kind) }, gempir.ParseMessage(tt.raw))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("emitted %v, want %v", got, tt.want)
			}
		})
	}
}

// TestOwnPartReleasesLeaseOffTheReadLoop is the NET-012 regression for PART:
// releasing the channel takes the lease's file lock and fsyncs, and it ran
// inline on the read loop, so a slow lease held every message and PING
// behind it for up to 3s, then closed the client.
func TestOwnPartReleasesLeaseOffTheReadLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := newBlockingLease()
		_, session, events := leasedClient(t, lease, "alpha")
		synctest.Wait()

		start := time.Now()
		session.deliver(&gempir.UserPartMessage{User: "viewer", Channel: "alpha"})
		if waited := time.Since(start); waited != 0 {
			t.Fatalf("own PART held the read loop for %v while the lease released the channel", waited)
		}
		synctest.Wait()
		if got := lease.removals(); !slices.Equal(got, []string{"alpha"}) {
			t.Fatalf("lease removals = %v, want [alpha]", got)
		}

		lease.unblock()
		synctest.Wait()
		for len(events) > 0 {
			if event := <-events; event.Kind == twitch.EventError {
				t.Fatalf("unexpected error event: %v", event.Err)
			}
		}
	})
}

// TestOwnPartEndsClientWhenLeaseReleasesBackUp covers the queue's limit: with
// one release stuck and the queue full, the next own PART ends the client
// rather than drop a release and hold a channel slot nobody uses.
func TestOwnPartEndsClientWhenLeaseReleasesBackUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := newBlockingLease()
		client, session, events := leasedClient(t, lease, "alpha")
		synctest.Wait()
		part := &gempir.UserPartMessage{User: "viewer", Channel: "alpha"}
		session.deliver(part)
		synctest.Wait() // maintenance now waits in Remove
		for range twitch.MaxJoinedChannels {
			session.deliver(part)
		}

		// Called directly: the fake delivers outside the session's read loop,
		// so dispatch's PART emit after Close would race the stream closing.
		var got []twitch.Event
		client.observeOwnPart("alpha", func(event twitch.Event) { got = append(got, event) })

		if len(got) != 1 || !errors.Is(got[0].Err, errLeaseReleaseStuck) {
			t.Fatalf("emitted %+v, want one errLeaseReleaseStuck error", got)
		}
		for range events {
		} // the stream closes: the client ended
	})
}

// TestConnectDisconnectsSessionThatRegistersAfterClose covers the dial window
// between the connect loop's done-check and registration. A Close landing
// there finds no open session to disconnect -- gempir reports "connection is
// not open" and Close treats that as success -- so without the OnConnect
// guard the session would finish connecting and stay open with no reference
// able to close it.
func TestConnectDisconnectsSessionThatRegistersAfterClose(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		session := &fakeIRCSession{onConnectGate: make(chan struct{})}
		client, err := NewClient(Config{
			ReservePermit:   func(context.Context, string, string) error { return nil },
			Username:        "viewer",
			OAuthToken:      "oauth:token",
			Channels:        []string{"example"},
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

		// Connect blocks on the gate before registration, so Wait lands in the dial window.
		synctest.Wait()
		if session.connectCalls() == 0 {
			t.Fatal("session Connect was not called")
		}

		// The session is mid-dial: Close's Disconnect finds nothing open, and
		// Close waits for startSession to finish tearing down.
		closedErr := make(chan error, 1)
		go func() { closedErr <- client.Close() }()
		synctest.Wait()
		if got := session.disconnectCalls(); got != 1 {
			t.Fatalf("disconnects after Close = %d, want 1", got)
		}

		// Registration completes after Close started; the guard must tear the
		// session down rather than leave it connected, letting Close finish.
		close(session.onConnectGate)
		if err := <-closedErr; err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
		closed := false
		for !closed {
			select {
			case _, ok := <-events:
				closed = !ok
			default:
				t.Fatal("events channel did not close")
			}
		}
		if got := session.disconnectCalls(); got != 2 {
			t.Fatalf("disconnects after late registration = %d, want 2: Close's own plus the registration guard", got)
		}
	})
}
