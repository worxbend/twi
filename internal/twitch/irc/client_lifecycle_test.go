package irc

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// TestIRCClientCloseStopsConnectLoop is the leak check for the session
// goroutine Connect starts. The auth-refresh loop lives on that goroutine.
// The bubble deadlocks if Close leaves it blocked in ConnectContext.
func TestIRCClientCloseStopsConnectLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := &fakeIRCSession{}
		session.holdOpen()
		client, err := NewClient(Config{
			Username:        "viewer",
			OAuthToken:      "oauth:token",
			Channels:        []string{"example"},
			sessionFactory:  fixedSession(session),
			reserveChannels: newBlockingLease().reserve,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if session.connectCalls() == 0 {
			t.Fatal("Connect returned before the session goroutine blocked")
		}

		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if session.disconnectCalls() == 0 {
			t.Fatal("Close left the session connected")
		}
	})
}

func TestIRCClientCloseCancelsValidateOAuthAndWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := &fakeIRCSession{}
		session.holdOpen()
		entered := make(chan struct{})
		canceled := make(chan struct{})
		client, err := NewClient(Config{
			Username:           "viewer",
			OAuthToken:         "oauth:token",
			Channels:           []string{"example"},
			ValidationInterval: time.Second,
			ValidateOAuth: func(ctx context.Context) error {
				close(entered)
				<-ctx.Done()
				close(canceled)
				return ctx.Err()
			},
			sessionFactory:  fixedSession(session),
			reserveChannels: newBlockingLease().reserve,
		})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		<-entered

		if err := client.Close(); err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
		select {
		case <-canceled:
		default:
			t.Fatal("Close returned before ValidateOAuth observed context cancellation")
		}
		for range events {
		}
	})
}

func TestIRCClientCloseCancelsRefreshOAuthAndWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := &fakeIRCSession{connectErr: gempir.ErrLoginAuthenticationFailed}
		entered := make(chan struct{})
		canceled := make(chan struct{})
		client, err := NewClient(Config{
			Username:   "viewer",
			OAuthToken: "oauth:token",
			Channels:   []string{"example"},
			RefreshOAuth: func(ctx context.Context, _ time.Time) (auth.RefreshResult, error) {
				close(entered)
				<-ctx.Done()
				close(canceled)
				return auth.RefreshResult{}, ctx.Err()
			},
			sessionFactory:  fixedSession(session),
			reserveChannels: newBlockingLease().reserve,
		})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		<-entered

		if err := client.Close(); err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
		select {
		case <-canceled:
		default:
			t.Fatal("Close returned before RefreshOAuth observed context cancellation")
		}
		for range events {
		}
	})
}

type orderedTeardownLease struct {
	*blockingLease
	onClose func()
}

func (l *orderedTeardownLease) Close() error {
	if l.onClose != nil {
		l.onClose()
	}
	return nil
}

type orderedTeardownSession struct {
	*fakeIRCSession
	onExit func()
}

func (s *orderedTeardownSession) ConnectContext(ctx context.Context) error {
	defer s.onExit()
	return s.fakeIRCSession.ConnectContext(ctx)
}

func TestIRCClientCloseReleasesLeaseAfterSocketTeardown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var order []string
		record := func(step string) {
			mu.Lock()
			order = append(order, step)
			mu.Unlock()
		}
		base := &fakeIRCSession{}
		base.holdOpen()
		session := &orderedTeardownSession{fakeIRCSession: base, onExit: func() { record("socket-exit") }}
		lease := &orderedTeardownLease{blockingLease: newBlockingLease(), onClose: func() { record("lease-close") }}

		client, err := NewClient(Config{
			Username:   "viewer",
			OAuthToken: "oauth:token",
			Channels:   []string{"example"},
			sessionFactory: func(_, _ string, _ []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
				base.bind(onConnect, onMessage)
				return session
			},
			reserveChannels: func(context.Context, string, []string) (leaseStore, error) { return lease, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		if err := client.Close(); err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
		for range events {
		}
		mu.Lock()
		got := slices.Clone(order)
		mu.Unlock()
		if want := []string{"socket-exit", "lease-close"}; !slices.Equal(got, want) {
			t.Fatalf("teardown order = %v, want %v", got, want)
		}
	})
}

func TestIRCClientPostRefreshAndBareSecretRedaction(t *testing.T) {
	t.Parallel()
	const (
		initialAccess  = "initial-access-marker"
		bareConfigured = "bare-configured-secret"
		rotatedAccess  = "rotated-access-marker"
		rotatedRefresh = "rotated-refresh-marker"
	)
	var logBuf bytes.Buffer
	logger := debuglog.New(&logBuf, debuglog.Options{Enabled: true})
	var mu sync.Mutex
	calls := 0
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		mu.Lock()
		defer mu.Unlock()
		calls++
		session := newFakeSession(username, token, channels, onConnect, onMessage)
		if calls == 1 {
			session.connectErr = gempir.ErrLoginAuthenticationFailed
		} else {
			session.connectErr = errors.New("dial \x1b[31m" + rotatedAccess + "\x1b[0m " + rotatedRefresh + " " + bareConfigured)
		}
		return session
	}
	client, err := NewClient(Config{
		Username: "viewer", OAuthToken: "oauth:" + initialAccess,
		Secrets: []secret.Secret{secret.NewSecret(bareConfigured)}, DebugLogger: logger,
		RefreshOAuth: func(context.Context, time.Time) (auth.RefreshResult, error) {
			return auth.RefreshResult{AccessToken: secret.NewSecret("oauth:" + rotatedAccess), RefreshToken: secret.NewSecret(rotatedRefresh)}, nil
		},
		Channels: []string{"example"}, sessionFactory: factory, reserveChannels: newBlockingLease().reserve,
	})
	if err != nil {
		t.Fatal(err)
	}
	events, err := client.Connect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var disconnectErr error
	for event := range events {
		if event.Kind == twitch.EventConnection && event.Connection.Type == twitch.ConnectionEventDisconnect {
			disconnectErr = event.Err
		}
	}
	if disconnectErr == nil {
		t.Fatal("expected disconnect error")
	}
	logger.Log(context.Background(), "post.refresh.check", debuglog.Err("detail", errors.New(rotatedAccess+" "+rotatedRefresh)))
	for _, leaked := range []string{initialAccess, bareConfigured, rotatedAccess, rotatedRefresh, "\x1b"} {
		if strings.Contains(disconnectErr.Error(), leaked) {
			t.Fatalf("disconnect error leaked %q: %q", leaked, disconnectErr.Error())
		}
		if strings.Contains(logBuf.String(), leaked) {
			t.Fatalf("debug log leaked %q: %s", leaked, logBuf.String())
		}
	}
}

func TestIRCClientCloseDuringBlockedReserveInitialLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		canceled := make(chan struct{})
		client, err := NewClient(Config{
			Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"},
			sessionFactory: fixedSession(&fakeIRCSession{}),
			reserveChannels: func(ctx context.Context, _ string, _ []string) (leaseStore, error) {
				close(entered)
				<-ctx.Done()
				close(canceled)
				return nil, ctx.Err()
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		connectErr := make(chan error, 1)
		go func() {
			_, err := client.Connect(t.Context())
			connectErr <- err
		}()
		<-entered

		if err := client.Close(); err != nil {
			t.Fatalf("Close err = %v, want nil", err)
		}
		select {
		case <-canceled:
		default:
			t.Fatal("Close returned before reserveInitialLease observed cancellation")
		}
		if err := <-connectErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("Connect err = %v, want context.Canceled", err)
		}
	})
}

type failingCloseLease struct {
	*blockingLease
	closeErr error
}

func (l *failingCloseLease) Close() error { return l.closeErr }

func TestIRCClientCloseJoinsLeaseCloseError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wantErr := errors.New("lease close sentinel")
		session := &fakeIRCSession{}
		session.holdOpen()
		lease := &failingCloseLease{blockingLease: newBlockingLease(), closeErr: wantErr}
		client, err := NewClient(Config{
			Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"},
			sessionFactory:  fixedSession(session),
			reserveChannels: func(context.Context, string, []string) (leaseStore, error) { return lease, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := client.Close(); !errors.Is(err, wantErr) {
			t.Fatalf("Close err = %v, want errors.Is(_, %v)", err, wantErr)
		}
		for range events {
		}
	})
}

type failingDisconnectSession struct {
	*fakeIRCSession
	disconnectErr error
}

func (s *failingDisconnectSession) Disconnect() error {
	_ = s.fakeIRCSession.Disconnect()
	return s.disconnectErr
}

func TestIRCClientStopPreservesDisconnectErrorForClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wantErr := errors.New("disconnect sentinel")
		base := &fakeIRCSession{}
		base.holdOpen()
		session := &failingDisconnectSession{fakeIRCSession: base, disconnectErr: wantErr}
		client, err := NewClient(Config{
			Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"},
			sessionFactory: func(_, _ string, _ []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
				base.bind(onConnect, onMessage)
				return session
			},
			reserveChannels: newBlockingLease().reserve,
		})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()

		// First stop() (e.g. from maintenance) captures stopErr; Close() must
		// still return it instead of dropping it behind closeOnce.
		if err := client.stop(); !errors.Is(err, wantErr) {
			t.Fatalf("stop err = %v, want %v", err, wantErr)
		}
		if err := client.Close(); !errors.Is(err, wantErr) {
			t.Fatalf("Close err = %v, want %v", err, wantErr)
		}
		for range events {
		}
	})
}
