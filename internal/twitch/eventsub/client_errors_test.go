package eventsub

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/worxbend/twi/internal/sendquota"
)

var errTransportSentinel = errors.New("transport sentinel")

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestDialErrorKeepsCauseWithoutSecrets pins NET-009 for the WebSocket dial:
// the failure keeps its fixed message and its cause, and never prints the
// token. Subscription errors are the helix adapter's and are pinned there.
func TestDialErrorKeepsCauseWithoutSecrets(t *testing.T) {
	const token = "s3cr3t-eventsub-token"
	failing := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", token, errTransportSentinel)
	})}
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: "wss://eventsub.invalid/ws", HTTPClient: failing})
	if err != nil {
		t.Fatal(err)
	}
	_, _, dialErr := client.welcome(context.Background(), "wss://eventsub.invalid/ws")
	if dialErr == nil || !errors.Is(dialErr, errTransportSentinel) {
		t.Fatalf("dial error = %v, want errors.Is to reach the transport sentinel", dialErr)
	}
	if strings.Contains(fmt.Sprintf("%+v", dialErr), token) {
		t.Errorf("dial error text leaked the token: %v", dialErr)
	}
	if dialErr.Error() != "EventSub WebSocket connection failed" || errors.Is(dialErr, websocket.ErrBadStatus) {
		t.Errorf("transport failure = %q (ErrBadStatus %t), want a connection failure", dialErr, errors.Is(dialErr, websocket.ErrBadStatus))
	}
}

// TestDialReportsRejectedHandshake pins that a server answering the opening
// handshake with a status other than 101 reads as a rejected handshake, not
// as a network failure, and still matches websocket.ErrBadStatus.
func TestDialReportsRejectedHandshake(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer server.Close()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	_, _, dialErr := client.welcome(context.Background(), endpoint)
	if dialErr == nil || dialErr.Error() != "EventSub WebSocket handshake rejected" || !errors.Is(dialErr, websocket.ErrBadStatus) {
		t.Fatalf("dial error = %v, want a rejected handshake that matches websocket.ErrBadStatus", dialErr)
	}
}

type stubSubscriber struct {
	cost Cost
	err  error
	got  []Subscription
}

func (s *stubSubscriber) Create(_ context.Context, sub Subscription) (Cost, error) {
	s.got = append(s.got, sub)
	return s.cost, s.err
}

// TestSubscribeThroughSubscriber pins NET-010: subscribe builds the request
// for the Subscriber port, returns its error unchanged, and still refuses a
// cost above Twitch's maximum.
func TestSubscribeThroughSubscriber(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cases := []struct {
		name    string
		stub    *stubSubscriber
		wantErr string
	}{
		{"created", &stubSubscriber{cost: Cost{Total: 1, Max: 10}}, ""},
		{"no maximum reported", &stubSubscriber{cost: Cost{Total: 5}}, ""},
		{"quota exhausted", &stubSubscriber{cost: Cost{Total: 11, Max: 10}}, "quota exhausted"},
		{"creator failure", &stubSubscriber{err: errTransportSentinel}, errTransportSentinel.Error()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: tc.stub, Channels: []Channel{{"alpha", "1"}}})
			if err != nil {
				t.Fatal(err)
			}
			err = client.subscribe(context.Background(), "session", Channel{"alpha", "1"}, "channel.moderate")
			if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("subscribe error = %v, want %q", err, tc.wantErr)
			}
			want := Subscription{Type: "channel.moderate", Version: "2", Condition: map[string]string{"broadcaster_user_id": "1", "moderator_user_id": "user"}, SessionID: "session"}
			if len(tc.stub.got) != 1 || fmt.Sprint(tc.stub.got[0]) != fmt.Sprint(want) {
				t.Fatalf("subscriptions = %+v, want [%+v]", tc.stub.got, want)
			}
		})
	}
}

func TestKeepaliveReadTimeoutClampsBounds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		keepalive int
		want      time.Duration
	}{
		{"negative", -30, 11 * time.Second},
		{"zero", 0, 11 * time.Second},
		{"below minimum", 5, 11 * time.Second},
		{"minimum", 10, 11 * time.Second},
		{"nominal", 30, 31 * time.Second},
		{"maximum", 600, 601 * time.Second},
		{"above maximum", 900, 601 * time.Second},
		{"max int", math.MaxInt, 601 * time.Second},
		{"min int", math.MinInt, 11 * time.Second},
	}
	for _, tc := range cases {
		if got := keepaliveReadTimeout(tc.keepalive); got != tc.want {
			t.Errorf("%s (%d): keepaliveReadTimeout = %v, want %v", tc.name, tc.keepalive, got, tc.want)
		}
	}
}

func TestReadFramesClampsOversizedKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			_, _, _ = socket.Read(ctx)
		}))
		network := server.Client()
		endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
		conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: network})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()

		out := make(chan readResult, 1)
		start := time.Now()
		go readFrames(ctx, conn, math.MaxInt, out)
		result := <-out
		elapsed := time.Since(start)
		if !errors.Is(result.err, context.DeadlineExceeded) {
			t.Fatalf("readFrames err = %v, want context.DeadlineExceeded", result.err)
		}
		if elapsed != 601*time.Second {
			t.Fatalf("readFrames timed out after %v, want 601s", elapsed)
		}
	})
}

func TestHandshakeRejectsRedirectsWithoutMutatingCallerClient(t *testing.T) {
	t.Parallel()
	var targetHits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/ws", http.StatusFound)
			return
		}
		targetHits++
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		_ = socket.Write(r.Context(), websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"session","keepalive_timeout_seconds":10}}}`))
	}))
	defer server.Close()

	callerClient := server.Client()
	origCheckRedirect := callerClient.CheckRedirect
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "/redirect"
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: endpoint, HTTPClient: callerClient})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.welcome(context.Background(), endpoint); err == nil {
		t.Fatal("welcome succeeded across HTTP redirect, want rejection")
	}
	if targetHits != 0 {
		t.Fatalf("redirect target received %d hits, want 0", targetHits)
	}
	if (callerClient.CheckRedirect == nil) != (origCheckRedirect == nil) {
		t.Fatal("NewClient mutated caller HTTPClient.CheckRedirect")
	}
}

func TestValidateReconnectURLRejectsUserinfoAndFragment(t *testing.T) {
	t.Parallel()
	const base = "wss://eventsub.wss.twitch.tv/ws"
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"valid same host and scheme", "wss://eventsub.wss.twitch.tv/ws?session=abc", false},
		{"different host", "wss://evil.example/ws", true},
		{"different scheme", "ws://eventsub.wss.twitch.tv/ws", true},
		{"userinfo present", "wss://user@eventsub.wss.twitch.tv/ws", true},
		{"user and password present", "wss://user:pass@eventsub.wss.twitch.tv/ws", true},
		{"fragment present", "wss://eventsub.wss.twitch.tv/ws#frag", true},
	}
	for _, tc := range cases {
		_, err := validateReconnectURL(tc.raw, base)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s (%q): err = %v, wantErr = %t", tc.name, tc.raw, err, tc.wantErr)
		}
	}
}

type blockingSubscriber struct {
	entered chan struct{}
}

func (s *blockingSubscriber) Create(ctx context.Context, _ Subscription) (Cost, error) {
	select {
	case <-s.entered:
	default:
		close(s.entered)
	}
	<-ctx.Done()
	return Cost{}, ctx.Err()
}

func TestEventSubConcurrentConnectAndCloseReleasesLeaseWithoutDeadlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			_ = socket.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"sess","keepalive_timeout_seconds":10}}}`))
			_, _, _ = socket.Read(ctx)
		}))
		network := server.Client()
		endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
		store := sendquota.NewStore(t.TempDir(), nil)
		sub := &blockingSubscriber{entered: make(chan struct{})}
		client, err := NewClient(Config{
			AccountLogin: "fixture", UserID: "user", Subscriber: sub,
			Channels: []Channel{{"alpha", "1"}}, Quota: store,
			URL: endpoint, HTTPClient: network,
		})
		if err != nil {
			t.Fatal(err)
		}
		connectErr := make(chan error, 1)
		go func() {
			_, err := client.Connect(ctx)
			connectErr <- err
		}()
		select {
		case <-sub.entered:
		case err := <-connectErr:
			t.Fatalf("Connect exited before subscribe: %v (cause: %v)", err, errors.Unwrap(err))
		}

		var closes sync.WaitGroup
		closeErrs := make(chan error, 2)
		for range 2 {
			closes.Go(func() { closeErrs <- client.Close() })
		}
		closes.Wait()
		close(closeErrs)
		for err := range closeErrs {
			if err != nil {
				t.Fatalf("Close err = %v, want nil", err)
			}
		}
		if err := <-connectErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("Connect err = %v, want context.Canceled", err)
		}
		lease, err := store.ReserveChannels(ctx, "fixture", []string{"alpha"})
		if err != nil {
			t.Fatalf("lease not released after raced Close: %v", err)
		}
		_ = lease.Close()
	})
}
