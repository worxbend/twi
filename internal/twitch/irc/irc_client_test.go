package irc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

func TestIRCClientAuthRefreshPersistenceFailureWarnsAndReconnectsWithRefreshedToken(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		sessions []*fakeIRCSession
	)
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		mu.Lock()
		defer mu.Unlock()
		session := newFakeSession(username, token, channels, onConnect, onMessage)
		if len(sessions) == 0 {
			session.connectErr = gempir.ErrLoginAuthenticationFailed
		}
		sessions = append(sessions, session)
		return session
	}

	now := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	var persisted []auth.RefreshResult
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:old-access-token",
		Secrets:    []secret.Secret{secret.NewSecret("old-refresh-token"), secret.NewSecret("client-secret")},
		RefreshOAuth: func(_ context.Context, at time.Time) (auth.RefreshResult, error) {
			if !at.Equal(now) {
				t.Errorf("refresh timestamp = %s, want the client clock", at)
			}
			return auth.RefreshResult{AccessToken: secret.NewSecret("oauth:new-access-token"), RefreshToken: secret.NewSecret("new-refresh-token")}, nil
		},
		Channels: []string{"example"},
		Now:      func() time.Time { return now },
		OnOAuthRefresh: func(_ context.Context, refreshed auth.RefreshResult) error {
			persisted = append(persisted, refreshed)
			return errors.New("cannot write oauth:new-access-token refresh_token=new-refresh-token client_secret=client-secret")
		},
		sessionFactory:  factory,
		reserveChannels: tempChannelLeases(t),
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}
	var gotEvents []twitch.Event
	for event := range events {
		gotEvents = append(gotEvents, event)
	}

	mu.Lock()
	gotSessions := append([]*fakeIRCSession(nil), sessions...)
	mu.Unlock()
	if len(gotSessions) != 2 {
		t.Fatalf("sessions = %d, want initial plus refreshed reconnect", len(gotSessions))
	}
	if gotSessions[1].token != "oauth:new-access-token" {
		t.Fatalf("replacement token = %q, want refreshed token", gotSessions[1].token)
	}
	if gotSessions[1].connectCalls() != 1 {
		t.Fatalf("replacement connect calls = %d, want 1", gotSessions[1].connectCalls())
	}
	if len(persisted) != 1 {
		t.Fatalf("persisted refresh callbacks = %d, want 1", len(persisted))
	}
	if persisted[0].AccessToken.Reveal() != "oauth:new-access-token" || persisted[0].RefreshToken.Reveal() != "new-refresh-token" {
		t.Fatalf("persisted tokens = (%q, %q), want refreshed tokens", persisted[0].AccessToken.Reveal(), persisted[0].RefreshToken.Reveal())
	}

	warning := ""
	for _, event := range gotEvents {
		if event.Kind == twitch.EventConnection && event.Connection.Type == twitch.ConnectionEventReconnect && strings.Contains(event.Connection.Reason, "could not save") {
			warning = event.Connection.Reason
			break
		}
	}
	if warning == "" {
		t.Fatalf("events missing refresh persistence warning: %#v", gotEvents)
	}
	for _, want := range []string{"warning:", "using refreshed credentials in memory", "twi login", "env/config"} {
		if !strings.Contains(warning, want) {
			t.Fatalf("warning missing %q: %q", want, warning)
		}
	}
	for _, forbidden := range []string{"old-access-token", "new-access-token", "old-refresh-token", "new-refresh-token", "client-secret"} {
		if strings.Contains(warning, forbidden) {
			t.Fatalf("warning leaked %q: %q", forbidden, warning)
		}
	}
}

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

// TestIRCClientRefreshesMoreThanOnce covers a session that outlives two token
// expiries, which any long stream does. connectWithAuthRefresh used to end in
// a bare `return next.Connect()`, so exactly one refresh was possible per
// process: the second expiry disconnected chat with no way back except
// restarting twi.
func TestIRCClientRefreshesMoreThanOnce(t *testing.T) {
	t.Parallel()
	var (
		mu       sync.Mutex
		sessions []*fakeIRCSession
	)
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		mu.Lock()
		defer mu.Unlock()
		session := newFakeSession(username, token, channels, onConnect, onMessage)
		// The first two connects are rejected, so two refreshes are needed
		// before the session establishes.
		if len(sessions) < 2 {
			session.connectErr = gempir.ErrLoginAuthenticationFailed
		}
		sessions = append(sessions, session)
		return session
	}

	var issued int
	refresh := func(context.Context, time.Time) (auth.RefreshResult, error) {
		mu.Lock()
		defer mu.Unlock()
		issued++
		return auth.RefreshResult{AccessToken: secret.NewSecret(fmt.Sprintf("oauth:new-access-token-%d", issued)), RefreshToken: secret.NewSecret(fmt.Sprintf("new-refresh-token-%d", issued))}, nil
	}

	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:        "viewer",
		OAuthToken:      "oauth:old-access-token",
		RefreshOAuth:    refresh,
		Channels:        []string{"example"},
		Now:             func() time.Time { return time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC) },
		sessionFactory:  factory,
		reserveChannels: tempChannelLeases(t),
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}
	for range events {
	}

	mu.Lock()
	got := append([]*fakeIRCSession(nil), sessions...)
	refreshes := issued
	mu.Unlock()

	if refreshes < 2 {
		t.Fatalf("token refreshes = %d, want at least 2; the second expiry must not end the session", refreshes)
	}
	if len(got) != 3 {
		t.Fatalf("sessions = %d, want initial plus two refreshed reconnects", len(got))
	}
	if got[2].token != "oauth:new-access-token-2" {
		t.Fatalf("final token = %q, want the second refreshed token", got[2].token)
	}
}

// TestIRCClientStopsRefreshingAfterRepeatedRejection bounds the loop: a server
// that keeps rejecting freshly minted tokens must not spin forever.
func TestIRCClientStopsRefreshingAfterRepeatedRejection(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	attempts := 0
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		session := newFakeSession(username, token, channels, onConnect, onMessage)
		session.connectErr = gempir.ErrLoginAuthenticationFailed
		return session
	}

	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:old",
		RefreshOAuth: func(context.Context, time.Time) (auth.RefreshResult, error) {
			return auth.RefreshResult{AccessToken: secret.NewSecret("oauth:still-rejected"), RefreshToken: secret.NewSecret("r")}, nil
		},
		Channels:        []string{"example"},
		Now:             func() time.Time { return time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC) },
		sessionFactory:  factory,
		reserveChannels: tempChannelLeases(t),
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatalf("Connect returned error: %v", err)
	}
	for range events {
	}

	mu.Lock()
	got := attempts
	mu.Unlock()
	if got > maxAuthRefreshes+1 {
		t.Fatalf("built %d sessions, want no more than %d; the refresh loop is unbounded", got, maxAuthRefreshes+1)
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

// TestConnectLoopStopsOnceClosed is a regression test for a leaked connection.
//
// The auth-refresh loop installs a replacement session and then loops back to
// connect it. A Close landing in that window disconnects the replacement --
// which has not connected yet, so it reports "not open" and that is treated as
// success -- and the loop would then open a fresh TCP and TLS session that
// nothing holds a reference to and nothing can ever close. On a long stream
// crossing several token expiries that leaks a live connection to Twitch per
// occurrence.
//
// The loop now checks c.done before connecting anything.
func TestConnectLoopStopsOnceClosed(t *testing.T) {
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:token",
		Channels:   []string{"example"},
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}

	session := &fakeIRCSession{}
	close(client.done) // the client has been closed

	if err := client.connectWithAuthRefresh(context.Background(), func(twitch.Event) {}, session); err != nil {
		t.Fatalf("connectWithAuthRefresh on a closed client = %v, want nil (clean shutdown)", err)
	}
	if got := session.connectCalls(); got != 0 {
		t.Errorf("Connect called %d times after Close, want 0: a connection was opened that nothing can close", got)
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
