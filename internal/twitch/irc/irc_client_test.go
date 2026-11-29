package irc

import (
	"context"
	"errors"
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
