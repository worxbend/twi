package irc

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// lockFree reports whether a lock is free once every other goroutine in the
// bubble has settled. Work blocked on a sync lock is not durably blocked, so
// it would hang synctest.Wait rather than fail the test: check the lock that
// work takes before waiting on it.
func lockFree(tryLock func() bool, unlock func()) bool {
	synctest.Wait()
	if !tryLock() {
		return false
	}
	unlock()
	return true
}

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
	synctest.Test(t, func(t *testing.T) {
		lease := newBlockingLease()
		client, session, _ := leasedClient(t, lease, "alpha")
		joined := make(chan error, 1)
		go func() { joined <- client.Join(context.Background(), "beta") }()
		if got := <-lease.adding; !slices.Equal(got, []string{"beta"}) {
			t.Fatalf("lease Add got %v, want [beta]", got)
		}
		// USERSTATE takes the client lock for reading.
		if !lockFree(client.mu.TryRLock, client.mu.RUnlock) {
			t.Fatal("USERSTATE delivery waited for a blocked lease Add: Join holds the client lock")
		}

		delivered := make(chan struct{})
		go func() {
			defer close(delivered)
			session.deliver(&gempir.UserStateMessage{Channel: "alpha", User: gempir.User{Badges: map[string]int{"moderator": 1}}})
		}()
		// On failure, let the stuck delivery finish before Close ends the stream.
		t.Cleanup(func() { lease.unblock(); <-delivered })
		synctest.Wait()
		select {
		case <-delivered:
		default:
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
	})
}

// TestJoinKeepsDepartThatLandsDuringLeaseAdd checks the merge after the
// unlocked Add: a Depart that completes while Join waits on the lease must
// not be undone when Join records its channels.
func TestJoinKeepsDepartThatLandsDuringLeaseAdd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := newBlockingLease()
		client, session, _ := leasedClient(t, lease, "alpha")
		joined := make(chan error, 1)
		go func() { joined <- client.Join(context.Background(), "beta") }()
		<-lease.adding
		// Part takes the client lock for writing.
		if !lockFree(client.mu.TryLock, client.mu.Unlock) {
			t.Fatal("Depart waited for a blocked lease Add: Join holds the client lock")
		}

		departed := make(chan error, 1)
		go func() { departed <- client.Part(context.Background(), "alpha") }()
		synctest.Wait()
		select {
		case err := <-departed:
			if err != nil {
				t.Fatalf("Depart = %v, want nil", err)
			}
		default:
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
	})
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
	if err := client.Part(context.Background(), "alpha"); err != nil {
		t.Fatalf("Depart error = %v", err)
	}
	if got := client.channels; len(got) != 1 || got[0] != "beta" {
		t.Fatalf("channels after depart = %#v, want [beta]", got)
	}
	if got := session.departed; len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("session departed = %#v, want [alpha]", got)
	}
}

func TestIRCClientJoinRejectsCanceledContextAndClosedClient(t *testing.T) {
	t.Parallel()
	lease := newBlockingLease()
	client, session, _ := leasedClient(t, lease, "alpha")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.Join(canceled, "beta"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Join(canceled) = %v, want context.Canceled", err)
	}
	if len(lease.adding) != 0 {
		t.Fatal("canceled Join still called lease.Add")
	}

	// Close while Join is blocked in lease.Add -> recordJoined must reject with ErrClientDisconnected.
	joined := make(chan error, 1)
	go func() { joined <- client.Join(context.Background(), "beta") }()
	<-lease.adding
	closeDone := make(chan error, 1)
	go func() { closeDone <- client.Close() }()
	<-client.done
	lease.unblock()
	if err := <-joined; !errors.Is(err, gempir.ErrClientDisconnected) {
		t.Fatalf("Join raced with Close = %v, want ErrClientDisconnected", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close err = %v", err)
	}
	if err := client.Join(context.Background(), "gamma"); !errors.Is(err, gempir.ErrClientDisconnected) {
		t.Fatalf("Join after Close = %v, want ErrClientDisconnected", err)
	}
	if slices.Contains(session.joinedChannels(), "beta") || slices.Contains(session.joinedChannels(), "gamma") {
		t.Fatalf("closed client still forwarded joins: %v", session.joinedChannels())
	}
}

func TestIRCClientConnectLeasesChannelsJoinedDuringInitialReserve(t *testing.T) {
	t.Parallel()
	reserveEntered := make(chan struct{})
	releaseReserve := make(chan struct{})
	lease := newBlockingLease()
	lease.unblock()
	session := &fakeIRCSession{}
	session.holdOpen()

	client, err := NewClient(Config{
		Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"alpha"},
		sessionFactory: fixedSession(session),
		reserveChannels: func(ctx context.Context, account string, channels []string) (leaseStore, error) {
			close(reserveEntered)
			<-releaseReserve
			return lease.reserve(ctx, account, channels)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	connectDone := make(chan error, 1)
	go func() {
		_, err := client.Connect(context.Background())
		connectDone <- err
	}()
	<-reserveEntered

	if err := client.Join(context.Background(), "beta"); err != nil {
		t.Fatalf("Join during initial reserve = %v", err)
	}
	close(releaseReserve)
	if err := <-connectDone; err != nil {
		t.Fatalf("Connect err = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if got := <-lease.adding; !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("lease.Add got %v, want [beta]", got)
	}
}

func TestIRCClientRecordJoinedRedirectsWhenLeaseInstalledConcurrently(t *testing.T) {
	t.Parallel()
	lease := newBlockingLease()
	lease.unblock()
	client, _, _ := leasedClient(t, lease, "alpha")
	// Simulate a Join that snapshotted lease == nil before Connect installed c.channelLease.
	session, installed, err := client.recordJoined(nil, []string{"beta"})
	if err != nil || session != nil || installed == nil {
		t.Fatalf("recordJoined(nil, [beta]) = (%v, %v, %v), want (nil, non-nil lease, nil)", session, installed, err)
	}
	if slices.Contains(joinedOnClient(client), "beta") {
		t.Fatal("recordJoined committed beta before lease.Add")
	}
}
