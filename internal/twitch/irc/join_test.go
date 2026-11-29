package irc

import (
	"context"
	"slices"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// lockWaitBound is how long a test waits for work that must not depend on a
// blocked lease. Passing runs finish at once; only a regression waits it out.
const lockWaitBound = 5 * time.Second

// leasedClient connects a client whose channel lease is lease, on a fake
// session held open like a live one. Cleanup unblocks the lease first, so a
// failed test never leaves Close waiting behind it.
func leasedClient(t *testing.T, lease *blockingLease, channels ...string) (*Client, *fakeIRCSession, <-chan twitch.Event) {
	t.Helper()
	session := &fakeIRCSession{}
	session.holdOpen()
	client, err := NewClient(Config{
		ReservePermit:   func(context.Context, string, string) error { return nil },
		Username:        "viewer",
		OAuthToken:      "oauth:token",
		Channels:        channels,
		sessionFactory:  fixedSession(session),
		reserveChannels: lease.reserve,
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}
	t.Cleanup(func() {
		lease.unblock()
		_ = client.Close()
		for range events {
		}
	})
	// The connect event resets roles; wait for it so it cannot land later and
	// wipe a role the test observes.
	if first := <-events; first.Kind != twitch.EventConnection || first.Connection.Type != twitch.ConnectionEventConnect {
		t.Fatalf("first event = %+v, want the connect event", first)
	}
	return client, session, events
}

func joinedOnClient(client *Client) []string {
	client.mu.RLock()
	defer client.mu.RUnlock()
	return slices.Clone(client.channels)
}

// TestJoinDoesNotBlockUserStateBehindLeaseAdd is the NET-012 regression:
// Join held Client.mu while the lease took a cross-process file lock and
// fsynced, and the read loop takes that lock to record a USERSTATE role, so
// a slow lease stalled chat delivery and PING handling.
func TestJoinDoesNotBlockUserStateBehindLeaseAdd(t *testing.T) {
	lease := newBlockingLease()
	client, session, _ := leasedClient(t, lease, "alpha")
	joined := make(chan error, 1)
	go func() { joined <- client.Join(context.Background(), "beta") }()
	if got := <-lease.adding; !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("lease Add got %v, want [beta]", got)
	}

	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		session.deliver(&gempir.UserStateMessage{Channel: "alpha", User: gempir.User{Badges: map[string]int{"moderator": 1}}})
	}()
	// On failure, let the stuck delivery finish before Close ends the stream.
	t.Cleanup(func() { lease.unblock(); <-delivered })
	select {
	case <-delivered:
	case <-time.After(lockWaitBound):
		t.Fatal("USERSTATE delivery waited for a blocked lease Add")
	}

	lease.unblock()
	if err := <-joined; err != nil {
		t.Fatalf("Join = %v, want nil", err)
	}
	if got := client.roles.forChannel("alpha"); got != sendquota.RoleModerator {
		t.Fatalf("role = %s, want moderator from the USERSTATE delivered mid-Join", got)
	}
	if got := joinedOnClient(client); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("channels = %v, want [alpha beta]", got)
	}
	if got := session.joinedChannels(); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("session joins = %v, want [beta]", got)
	}
}

// TestJoinKeepsDepartThatLandsDuringLeaseAdd checks the merge after the
// unlocked Add: a Depart that completes while Join waits on the lease must
// not be undone when Join records its channels.
func TestJoinKeepsDepartThatLandsDuringLeaseAdd(t *testing.T) {
	lease := newBlockingLease()
	client, session, _ := leasedClient(t, lease, "alpha")
	joined := make(chan error, 1)
	go func() { joined <- client.Join(context.Background(), "beta") }()
	<-lease.adding

	departed := make(chan error, 1)
	go func() { departed <- client.Depart(context.Background(), "alpha") }()
	select {
	case err := <-departed:
		if err != nil {
			t.Fatalf("Depart = %v, want nil", err)
		}
	case <-time.After(lockWaitBound):
		t.Fatal("Depart waited for a blocked lease Add")
	}

	lease.unblock()
	if err := <-joined; err != nil {
		t.Fatalf("Join = %v, want nil", err)
	}
	if got := joinedOnClient(client); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("channels = %v, want [beta]: the Depart must survive the Join", got)
	}
	if got := session.joinedChannels(); !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("session joins = %v, want [beta]", got)
	}
}

// Join and Depart also maintain the reconnect channel list, so a reconnect
// rejoins what is open now rather than what was configured at startup.
func TestIRCClientJoinAndDepartTrackChannels(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:secret-token",
		Channels:   []string{"alpha"},
		sessionFactory: func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
			session.username, session.token, session.channels = username, token, channels
			session.bind(onConnect, onMessage)
			return session
		},
	})
	if err != nil {
		t.Fatalf("NewClient error = %v", err)
	}
	if err := client.Join(context.Background(), "#Beta"); err != nil {
		t.Fatalf("Join error = %v", err)
	}
	if got := client.channels; len(got) != 2 || got[1] != "beta" {
		t.Fatalf("channels after join = %#v, want [alpha beta]", got)
	}
	// Joining an open channel again must not duplicate it in the list.
	if err := client.Join(context.Background(), "beta"); err != nil {
		t.Fatalf("second Join error = %v", err)
	}
	if got := client.channels; len(got) != 2 {
		t.Fatalf("channels after duplicate join = %#v, want 2 entries", got)
	}
	if err := client.Depart(context.Background(), "alpha"); err != nil {
		t.Fatalf("Depart error = %v", err)
	}
	if got := client.channels; len(got) != 1 || got[0] != "beta" {
		t.Fatalf("channels after depart = %#v, want [beta]", got)
	}
	if got := session.departed; len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("session departed = %#v, want [alpha]", got)
	}
}
