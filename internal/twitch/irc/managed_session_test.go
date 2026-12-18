package irc

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func managedPipe(t *testing.T, channels []string) (*managedSession, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	session := newManagedSession("viewer", "oauth:test-token", channels, nil, nil)
	session.dial = func(context.Context) (net.Conn, error) { return client, nil }
	session.reserve = func(context.Context, sendquota.ConnectionKind, int) error { return nil }
	return session, server
}
func initialSetup(t *testing.T, server net.Conn) *bufio.Reader {
	t.Helper()
	reader := bufio.NewReader(server)
	for _, prefix := range []string{"CAP REQ :twitch.tv/tags twitch.tv/commands twitch.tv/membership", "PASS oauth:test-token", "NICK viewer"} {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Error(err)
			return reader
		}
		if strings.TrimSpace(line) != prefix {
			t.Errorf("setup=%q want=%q", line, prefix)
		}
	}
	return reader
}
func sessionResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(time.Second):
		t.Fatal("session did not stop")
		return nil
	}
}

// dispatchedName names the message type the session forwarded.
func dispatchedName(t *testing.T, message gempir.Message) string {
	t.Helper()
	switch m := message.(type) {
	case *gempir.PrivateMessage:
		if m.Message != "hello" || m.ID != "message-id" {
			t.Errorf("message=%+v", m)
		}
		return "private"
	case *gempir.NoticeMessage:
		return "notice"
	case *gempir.UserNoticeMessage:
		return "usernotice"
	case *gempir.RoomStateMessage:
		return "room"
	case *gempir.ClearChatMessage:
		return "clearchat"
	case *gempir.ClearMessage:
		return "clearmsg"
	case *gempir.UserStateMessage:
		return "userstate"
	case *gempir.UserJoinMessage:
		return "join"
	case *gempir.UserPartMessage:
		return "part"
	case *gempir.RawMessage:
		return "raw"
	}
	return fmt.Sprintf("%T", message)
}

func TestManagedSessionDispatchAndReplies(t *testing.T) {
	session, server := managedPipe(t, []string{"alpha"})
	seen := make(chan string, 16)
	session.onConnect = func() { seen <- "connected" }
	session.onMessage = func(message gempir.Message) { seen <- dispatchedName(t, message) }
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- session.ConnectContext(ctx) }()
	reader := initialSetup(t, server)
	fmt.Fprint(server, ":tmi.twitch.tv 001 viewer :Welcome\r\n")
	line, err := reader.ReadString('\n')
	if err != nil || line != "JOIN #alpha\r\n" {
		t.Fatalf("join=%q err=%v", line, err)
	}
	for _, wire := range []string{
		"@id=message-id;user-id=2;room-id=1 :person!person@person.tmi.twitch.tv PRIVMSG #alpha :hello",
		"@msg-id=slow_on :tmi.twitch.tv NOTICE #alpha :Slow mode enabled",
		"@msg-id=sub;room-id=1 :tmi.twitch.tv USERNOTICE #alpha :subscribed",
		"@room-id=1;slow=0 :tmi.twitch.tv ROOMSTATE #alpha",
		"@room-id=1;target-user-id=2 :tmi.twitch.tv CLEARCHAT #alpha :person",
		"@target-msg-id=message-id :tmi.twitch.tv CLEARMSG #alpha :hello",
		"@user-id=2 :tmi.twitch.tv USERSTATE #alpha",
		":person!person@person.tmi.twitch.tv JOIN #alpha",
		":person!person@person.tmi.twitch.tv PART #alpha",
		":tmi.twitch.tv 372 viewer :motd",
	} {
		fmt.Fprint(server, wire+"\r\n")
	}
	session.Say("alpha", actionWireText("waves"))
	session.Reply("alpha", "parent-id", "reply")
	action, _ := reader.ReadString('\n')
	reply, _ := reader.ReadString('\n')
	if action != "PRIVMSG #alpha :\x01ACTION waves\x01\r\n" || reply != "@reply-parent-msg-id=parent-id PRIVMSG #alpha :reply\r\n" {
		t.Fatalf("action=%q reply=%q", action, reply)
	}
	for _, want := range []string{"connected", "private", "notice", "usernotice", "room", "clearchat", "clearmsg", "userstate", "join", "part", "raw"} {
		select {
		case got := <-seen:
			if got != want {
				t.Errorf("got %s want %s", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("missing callback %s", want)
		}
	}
	cancel()
	if !errors.Is(sessionResult(t, result), context.Canceled) {
		t.Fatal("session did not honor context")
	}
}
func TestManagedQuotaWaitDoesNotStarveKeepalives(t *testing.T) {
	session, server := managedPipe(t, []string{"alpha"})
	waiting := make(chan struct{})
	session.reserve = func(ctx context.Context, kind sendquota.ConnectionKind, count int) error {
		if kind == "joins" {
			close(waiting)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- session.ConnectContext(ctx) }()
	reader := initialSetup(t, server)
	fmt.Fprint(server, ":tmi.twitch.tv 001 viewer :Welcome\r\n")
	<-waiting
	fmt.Fprint(server, "PING :tmi.twitch.tv\r\n")
	server.SetReadDeadline(time.Now().Add(time.Second))
	line, err := reader.ReadString('\n')
	if err != nil || line != "PONG :tmi.twitch.tv\r\n" {
		t.Fatalf("keepalive=%q err=%v", line, err)
	}
	cancel()
	if !errors.Is(sessionResult(t, result), context.Canceled) {
		t.Fatal("quota wait did not cancel")
	}
}
func TestManagedAuthAndDisconnectNeverReconnectInternally(t *testing.T) {
	for _, test := range []struct {
		name, wire string
		auth       bool
	}{{"rejected", ":tmi.twitch.tv NOTICE * :Login authentication failed\r\n", true}, {"directed", ":tmi.twitch.tv RECONNECT\r\n", false}, {"eof", "", false}} {
		t.Run(test.name, func(t *testing.T) {
			session, server := managedPipe(t, nil)
			var dials, auth atomic.Int32
			dial := session.dial
			session.dial = func(ctx context.Context) (net.Conn, error) { dials.Add(1); return dial(ctx) }
			session.reserve = func(context.Context, sendquota.ConnectionKind, int) error { auth.Add(1); return nil }
			result := make(chan error, 1)
			go func() { result <- session.ConnectContext(t.Context()) }()
			initialSetup(t, server)
			if test.wire != "" {
				fmt.Fprint(server, test.wire)
			} else {
				server.Close()
			}
			err := sessionResult(t, result)
			if err == nil {
				t.Fatal("disconnect accepted as success")
			}
			if test.auth && !errors.Is(err, errLoginRejected) {
				t.Fatalf("authentication=%v", err)
			}
			if dials.Load() != 1 || auth.Load() != 1 {
				t.Fatalf("hidden reconnect: dials=%d auth=%d", dials.Load(), auth.Load())
			}
		})
	}
}

// tlsIRCListener listens on loopback with httptest's TLS certificate and
// returns a session dial func that trusts it.
func tlsIRCListener(t *testing.T) (net.Listener, func(context.Context) (net.Conn, error)) {
	t.Helper()
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(fixture.Close)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", fixture.TLS.Clone())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	trust := fixture.Client().Transport.(*http.Transport).TLSClientConfig
	return listener, func(ctx context.Context) (net.Conn, error) {
		dialer := tls.Dialer{Config: trust.Clone()}
		return dialer.DialContext(ctx, "tcp", listener.Addr().String())
	}
}

func TestManagedTLSAndAuthPermitsPerReplacement(t *testing.T) {
	tlsListener, dial := tlsIRCListener(t)
	var serverWorkers sync.WaitGroup
	serverWorkers.Go(func() {
		for range 2 {
			conn, err := tlsListener.Accept()
			if err != nil {
				return
			}
			reader := bufio.NewReader(conn)
			for range 3 {
				if _, err = reader.ReadString('\n'); err != nil {
					conn.Close()
					return
				}
			}
			conn.Close()
		}
	})
	var permits atomic.Int32
	for range 2 {
		session := newManagedSession("viewer", "oauth:test-token", nil, nil, nil)
		session.reserve = func(context.Context, sendquota.ConnectionKind, int) error { permits.Add(1); return nil }
		session.dial = dial
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		err := session.ConnectContext(ctx)
		cancel()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("TLS session result=%v", err)
		}
	}
	serverWorkers.Wait()
	if permits.Load() != 2 {
		t.Fatalf("replacement auth permits=%d", permits.Load())
	}
}

// TestClientCloseAfterServerDropOverTLS is the close that follows a server
// drop. The session's deferred Close already closed the TLS socket, so the
// second close in Client.Close finds net.ErrClosed, which is not a failure.
func TestClientCloseAfterServerDropOverTLS(t *testing.T) {
	t.Parallel()
	listener, dial := tlsIRCListener(t)
	var server sync.WaitGroup
	server.Go(func() {
		conn, err := listener.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		for range 3 {
			if _, err := reader.ReadString('\n'); err != nil {
				t.Error(err)
				return
			}
		}
		fmt.Fprint(conn, ":tmi.twitch.tv 001 viewer :Welcome\r\n")
		if line, err := reader.ReadString('\n'); err != nil || line != "JOIN #alpha\r\n" {
			t.Errorf("join=%q err=%v", line, err)
		}
	})
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		session := newManagedSession(username, token, channels, onConnect, onMessage)
		session.dial = dial
		session.reserve = func(context.Context, sendquota.ConnectionKind, int) error { return nil }
		return session
	}
	client, err := NewClient(Config{Username: "viewer", OAuthToken: "oauth:test-token", Channels: []string{"alpha"}, sessionFactory: factory, reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var last twitch.Event
	for event := range events {
		last = event
	}
	server.Wait()
	if ctx.Err() != nil {
		t.Fatal("session outlived the server drop")
	}
	if last.Kind != twitch.EventConnection || last.Connection.Type != twitch.ConnectionEventDisconnect || last.Connection.Err == nil {
		t.Fatalf("last event = %+v, want the drop reported as a failed disconnect", last)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close after the server dropped the connection = %v, want nil", err)
	}
}

func serveAuthRefreshPipe(t *testing.T, server net.Conn, generation int32) {
	t.Helper()
	defer server.Close()
	reader := bufio.NewReader(server)
	for i := range 3 {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		if i == 1 {
			expected := "PASS oauth:first\r\n"
			if generation == 2 {
				expected = "PASS oauth:second\r\n"
			}
			if line != expected {
				t.Errorf("generation%d token mismatch", generation)
			}
		}
	}
	if generation == 1 {
		fmt.Fprint(server, ":tmi.twitch.tv NOTICE * :Login authentication failed\r\n")
		return
	}
	fmt.Fprint(server, ":tmi.twitch.tv 001 viewer :Welcome\r\n")
	if _, err := reader.ReadString('\n'); err != nil {
		return
	}
	fmt.Fprint(server, "@room-id=1 :tmi.twitch.tv ROOMSTATE #alpha\r\n")
	_, _ = reader.ReadString('\n')
}

func waitForRefreshedReady(t *testing.T, ctx context.Context, events <-chan chatservice.Event) {
	t.Helper()
	for {
		select {
		case event := <-events:
			if event.Kind == chatservice.EventGap || event.Kind == chatservice.EventFailed {
				t.Fatalf("strict startup recovery failed: %+v", event)
			}
			if event.Kind == chatservice.EventReceived && event.Twitch.Kind == twitch.EventNotice && event.Twitch.Notice.AuthFailed {
				t.Fatal("recoverable rejection reported as terminal auth failure")
			}
			if event.Kind == chatservice.EventReady {
				return
			}
		case <-ctx.Done():
			t.Fatal("refreshed adapter never became ready")
		}
	}
}

func TestManagedAdapterRefreshesBeforeReportingAuthFailure(t *testing.T) {
	t.Parallel()
	var sessions, refreshes atomic.Int32
	var servers sync.WaitGroup
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		session, server := managedPipe(t, channels)
		session.username, session.token = username, token
		session.onConnect, session.onMessage = onConnect, onMessage
		generation := sessions.Add(1)
		servers.Go(func() { serveAuthRefreshPipe(t, server, generation) })
		return session
	}
	client, err := NewClient(Config{Username: "viewer", OAuthToken: "oauth:first", Channels: []string{"alpha"}, RefreshOAuth: func(context.Context, time.Time) (auth.RefreshResult, error) {
		refreshes.Add(1)
		return auth.RefreshResult{AccessToken: secret.NewSecret("oauth:second"), RefreshToken: secret.NewSecret("refresh")}, nil
	}, sessionFactory: factory, reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	service, err := chatservice.New(chatservice.Config{Factory: func(context.Context) (chatservice.Reader, error) { return client, nil }, Channels: twitchtest.MustChannels("alpha"), ConnectTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	events, err := service.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitForRefreshedReady(t, ctx, events)
	if sessions.Load() != 2 || refreshes.Load() != 1 {
		t.Fatalf("sessions=%d refreshes=%d", sessions.Load(), refreshes.Load())
	}
	cancel()
	client.Close()
	servers.Wait()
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

func TestManagedSessionAfterFuncCancelsBlockedReadCleanly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session, server := managedPipe(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { result <- session.ConnectContext(ctx) }()
		initialSetup(t, server)
		fmt.Fprint(server, ":tmi.twitch.tv 001 viewer :Welcome\r\n")
		synctest.Wait()
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("ConnectContext err = %v, want context.Canceled", err)
		}
	})
}

func TestManagedSessionJoinRespectsSessionDone(t *testing.T) {
	t.Parallel()
	session := newManagedSession("viewer", "oauth:test-token", nil, nil, nil)
	done := make(chan struct{})
	close(done)
	session.registered = true
	session.sessionDone = done
	for range cap(session.joins) {
		session.joins <- "filled"
	}
	session.Join("alpha")
	if session.terminal != nil {
		t.Fatalf("Join on ended session overwrote terminal = %v, want nil", session.terminal)
	}
}

func TestManagedSessionAnswerWireStripsControlCharsFromPong(t *testing.T) {
	t.Parallel()
	session := newManagedSession("viewer", "oauth:test-token", nil, nil, nil)
	consumed := session.answerWire(context.Background(), &gempir.PingMessage{
		Message: "tmi.twitch.tv\r\nPRIVMSG #victim :injected\x00\u0085",
	})
	if !consumed {
		t.Fatal("PING was not consumed")
	}
	select {
	case line := <-session.controls:
		if strings.ContainsAny(line, "\r\n\x00\u0085") {
			t.Fatalf("PONG payload retained control characters: %q", line)
		}
		if want := "PONG :tmi.twitch.tvPRIVMSG #victim :injected"; line != want {
			t.Fatalf("PONG line = %q, want %q", line, want)
		}
	default:
		t.Fatal("answerWire did not enqueue PONG")
	}
}
