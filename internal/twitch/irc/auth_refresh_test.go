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

	t.Run("reconnects with the refreshed token", func(t *testing.T) {
		if len(gotSessions) != 2 {
			t.Fatalf("sessions = %d, want initial plus refreshed reconnect", len(gotSessions))
		}
		if gotSessions[1].token != "oauth:new-access-token" {
			t.Fatalf("replacement token = %q, want refreshed token", gotSessions[1].token)
		}
		if gotSessions[1].connectCalls() != 1 {
			t.Fatalf("replacement connect calls = %d, want 1", gotSessions[1].connectCalls())
		}
	})

	t.Run("persists the refresh once", func(t *testing.T) {
		if len(persisted) != 1 {
			t.Fatalf("persisted refresh callbacks = %d, want 1", len(persisted))
		}
		if persisted[0].AccessToken.Reveal() != "oauth:new-access-token" || persisted[0].RefreshToken.Reveal() != "new-refresh-token" {
			t.Fatalf("persisted tokens = (%q, %q), want refreshed tokens", persisted[0].AccessToken.Reveal(), persisted[0].RefreshToken.Reveal())
		}
	})

	t.Run("warns without leaking secrets", func(t *testing.T) {
		assertRefreshPersistenceWarning(t, gotEvents)
	})
}

func assertRefreshPersistenceWarning(t *testing.T, gotEvents []twitch.Event) {
	t.Helper()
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
