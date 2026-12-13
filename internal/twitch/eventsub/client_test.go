package eventsub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

func TestWebSocketSubscribeDeduplicateRevocation(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	subscriber := newRecordingSubscriber()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		conn.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"session","keepalive_timeout_seconds":10}}}`))
		select {
		case <-subscriber.all:
		case <-ctx.Done():
			return
		}
		message := `{"metadata":{"message_type":"notification","message_id":"delivery","message_timestamp":"2026-01-01T00:00:00Z","subscription_type":"channel.chat.message"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","chatter_user_id":"2","chatter_user_login":"viewer","message_id":"chat-id","message":{"text":"hi"}}}}`
		conn.Write(ctx, websocket.MessageText, []byte(message))
		conn.Write(ctx, websocket.MessageText, []byte(message))
		conn.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"revocation"},"payload":{"subscription":{"status":"authorization_revoked"}}}`))
		<-ctx.Done()
	}))
	defer server.Close()
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: subscriber, Channels: []Channel{{"alpha", "1"}}, URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var messages, ready, revoked int
	for event := range events {
		switch event.Kind {
		case twitch.EventMessage:
			messages++
			if event.Message.ID != "chat-id" || event.Message.DeliveryID != "delivery" {
				t.Fatalf("IDs mixed: %+v", event.Message)
			}
		case twitch.EventChannelReady:
			ready++
		case twitch.EventError:
			revoked++
		}
	}
	if messages != 1 || ready != 1 || revoked != 1 || subscriber.created.Load() != int32(len(readSubscriptions())) {
		t.Fatalf("messages=%d ready=%d revoked=%d subscriptions=%d", messages, ready, revoked, subscriber.created.Load())
	}
}

// recordingSubscriber counts created subscriptions and closes all once every
// read subscription of one channel exists.
type recordingSubscriber struct {
	created atomic.Int32
	all     chan struct{}
}

func newRecordingSubscriber() *recordingSubscriber {
	return &recordingSubscriber{all: make(chan struct{})}
}

func (s *recordingSubscriber) Create(context.Context, Subscription) (Cost, error) {
	if s.created.Add(1) == int32(len(readSubscriptions())) {
		close(s.all)
	}
	return Cost{Total: 0, Max: 10}, nil
}
func TestWelcomeTimeout(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()
	client, _ := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: "ws" + strings.TrimPrefix(server.URL, "http"), ConnectTimeout: 10 * time.Millisecond})
	_, err := client.Connect(context.Background())
	if err == nil {
		t.Fatal("missing welcome accepted")
	}
	if err.Error() != "EventSub welcome missing or invalid" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("welcome timeout error = %v, want safe error wrapping DeadlineExceeded", err)
	}
}
func TestModerationAndSharedSource(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var frame envelope
	json.Unmarshal([]byte(`{"metadata":{"message_type":"notification","message_id":"delivery","subscription_type":"channel.chat.message_delete"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","target_user_id":"2","message_id":"removed"}}}`), &frame)
	event, err := normalize(frame)
	if err != nil {
		t.Fatal(err)
	}
	if event.Moderation.TargetMessageID != "removed" || event.Moderation.TargetUserID != "2" {
		t.Fatalf("delete: %+v", event)
	}
}

// TestDirectedHandoverRetainsOldNotifications pins that a session_reconnect
// handover loses no notification Twitch sent on the old socket. The old and
// new sockets are separate streams, so an old frame can arrive after the new
// socket's first notification, and the client must keep reading the old
// socket until Twitch closes it. The synctest bubble and the in-memory test
// network force that order without a real timeout.
func TestDirectedHandoverRetainsOldNotifications(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		fixture := &handoverFixture{ctx: t.Context(), subscriber: newRecordingSubscriber(), newDelivered: make(chan struct{})}
		server := httptest.NewTestServer(t, fixture)
		network := server.Client() // starts the in-memory network and sets server.URL
		fixture.endpoint = "ws" + strings.TrimPrefix(server.URL, "http")
		client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: fixture.subscriber, Channels: []Channel{{"alpha", "1"}}, URL: fixture.endpoint + "/ws", HTTPClient: network})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = client.Close()
			for range events { // run closes events after its own Close releases the lease files in TempDir
			}
		}()
		awaitMessage(t, events, "new-id")
		close(fixture.newDelivered)
		synctest.Wait()
		select {
		case e := <-events:
			if e.Kind != twitch.EventMessage || e.Message.ID != "chat-id" {
				t.Fatalf("event after the old socket's last notification = %+v, want message chat-id", e)
			}
		default:
			t.Fatal("handover dropped the notification still in flight on the old socket")
		}
		if fixture.subscriber.created.Load() != int32(len(readSubscriptions())) {
			t.Fatal("handover resubscribed")
		}
	})
}

// handoverFixture serves an EventSub session that Twitch moves from /ws to
// /next. The old socket sends its last notification only after the test has
// received the new socket's first one.
type handoverFixture struct {
	ctx          context.Context
	endpoint     string
	subscriber   *recordingSubscriber
	newDelivered chan struct{}
}

func (f *handoverFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer socket.CloseNow()
	socket.Write(f.ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"session","keepalive_timeout_seconds":10}}}`))
	if r.URL.Path == "/ws" {
		if !f.await(f.subscriber.all) {
			return
		}
		data := fmt.Sprintf(`{"metadata":{"message_type":"session_reconnect"},"payload":{"session":{"reconnect_url":%q}}}`, f.endpoint+"/next")
		socket.Write(f.ctx, websocket.MessageText, []byte(data))
		if !f.await(f.newDelivered) {
			return
		}
		socket.Write(f.ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"notification","message_id":"during-handover","subscription_type":"channel.chat.message"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","message_id":"chat-id","message":{"text":"handover"}}}}`))
	} else {
		socket.Write(f.ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"notification","message_id":"new","subscription_type":"channel.chat.message"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","message_id":"new-id","message":{"text":"new"}}}}`))
	}
	_, _, _ = socket.Read(f.ctx) // hold the socket open until the client or the test ends it
}

// await blocks until ready closes or the test ends, and reports which.
func (f *handoverFixture) await(ready <-chan struct{}) bool {
	select {
	case <-ready:
		return true
	case <-f.ctx.Done():
		return false
	}
}

// awaitMessage reads events until the chat message with id arrives. A
// connection or error event on the way is a false handover gap.
func awaitMessage(t *testing.T, events <-chan twitch.Event, id string) {
	t.Helper()
	for e := range events {
		if e.Kind == twitch.EventConnection || e.Kind == twitch.EventError {
			t.Fatalf("false handover gap: %+v", e)
		}
		if e.Kind == twitch.EventMessage && e.Message.ID == id {
			return
		}
	}
	t.Fatalf("events closed before message %s arrived", id)
}

// serveFrames starts an EventSub fixture that sends a welcome, waits for every
// read subscription, then writes frames in order and holds the socket open
// until the test ends. It returns a client configured for channel alpha.
func serveFrames(t *testing.T, frames ...string) *Client {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	subscriber := newRecordingSubscriber()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		ctx := t.Context()
		socket.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"session","keepalive_timeout_seconds":10}}}`))
		select {
		case <-subscriber.all:
		case <-ctx.Done():
			return
		}
		for _, frame := range frames {
			if socket.Write(ctx, websocket.MessageText, []byte(frame)) != nil {
				return
			}
		}
		_, _, _ = socket.Read(ctx)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: subscriber, Channels: []Channel{{"alpha", "1"}}, URL: "ws" + strings.TrimPrefix(server.URL, "http")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestMalformedNotificationDoesNotEndSession pins NET-029: a notification that
// does not decode is skipped with a non-terminal notice and counted, and the
// next notification on the same session still arrives.
func TestMalformedNotificationDoesNotEndSession(t *testing.T) {
	malformed := `{"metadata":{"message_type":"notification","message_id":"bad","subscription_type":"channel.chat.message"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","chatter_user_name":5,"message_id":"bad-id","message":{"text":"bad"}}}}`
	valid := `{"metadata":{"message_type":"notification","message_id":"good","subscription_type":"channel.chat.message"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","message_id":"good-id","message":{"text":"good"}}}}`
	client := serveFrames(t, malformed, valid)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var notices []twitch.Notice
	for event := range events {
		switch event.Kind {
		case twitch.EventError:
			t.Fatalf("malformed notification ended the session: %v", event.Err)
		case twitch.EventNotice:
			notices = append(notices, event.Notice)
		case twitch.EventMessage:
			if event.Message.ID != "good-id" {
				t.Fatalf("message = %+v, want the valid notification", event.Message)
			}
			if len(notices) != 1 || notices[0].ID != "eventsub_malformed" || notices[0].Channel != "alpha" || notices[0].Text == "" {
				t.Fatalf("notices = %+v, want one eventsub_malformed notice for alpha", notices)
			}
			if err := client.TerminalError(); err != nil {
				t.Fatalf("TerminalError() = %v, want nil", err)
			}
			if n := client.MalformedNotifications(); n != 1 {
				t.Fatalf("MalformedNotifications() = %d, want 1", n)
			}
			return
		}
	}
	t.Fatal("session ended before the valid notification arrived")
}

// TestLostConnectionStampsConfigNow pins that run stamps connection events
// with Config.Now: a frame that does not decode ends the session with one
// disconnect event at the injected time.
func TestLostConnectionStampsConfigNow(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("UTC+9", 9*60*60))
	client := serveFrames(t, "not json")
	client.config.Now = func() time.Time { return at }
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var disconnects []twitch.ConnectionEvent
	for event := range events {
		if event.Kind == twitch.EventConnection {
			disconnects = append(disconnects, event.Connection)
		}
	}
	if len(disconnects) != 1 {
		t.Fatalf("connection events = %+v, want 1 disconnect", disconnects)
	}
	got := disconnects[0]
	if got.Type != twitch.ConnectionEventDisconnect || !got.At.Equal(at.UTC()) || got.Reason != "EventSub connection lost" {
		t.Fatalf("disconnect = %+v, want type=%v at=%v reason=%q", got, twitch.ConnectionEventDisconnect, at.UTC(), "EventSub connection lost")
	}
	var syntaxErr *json.SyntaxError
	if got.Err == nil || got.Err.Error() != "EventSub connection lost" || !errors.As(got.Err, &syntaxErr) {
		t.Fatalf("disconnect err = %v, want safe error wrapping json.SyntaxError", got.Err)
	}
}

// serveFramesInBubble starts an in-memory EventSub fixture inside a synctest
// bubble that writes frames in order after subscriptions complete.
func serveFramesInBubble(t *testing.T, frames ...string) *Client {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	subscriber := newRecordingSubscriber()
	ctx := t.Context()
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		socket.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"session","keepalive_timeout_seconds":10}}}`))
		select {
		case <-subscriber.all:
		case <-ctx.Done():
			return
		}
		for _, frame := range frames {
			if socket.Write(ctx, websocket.MessageText, []byte(frame)) != nil {
				return
			}
		}
		_, _, _ = socket.Read(ctx)
	}))
	network := server.Client()
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: subscriber, Channels: []Channel{{"alpha", "1"}}, URL: "ws" + strings.TrimPrefix(server.URL, "http"), HTTPClient: network})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestOverflowDropsOldestEvent pins NET-015: EventSub shares IRC's overflow
// policy. With nobody reading, a full buffer keeps the newest events,
// including the final revocation error, and DroppedEvents counts the
// discarded oldest ones.
func TestOverflowDropsOldestEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const notifications = defaultBuffer + 72
		frames := make([]string, 0, notifications+1)
		for i := range notifications {
			frames = append(frames, fmt.Sprintf(`{"metadata":{"message_type":"notification","message_id":"d%d","subscription_type":"channel.chat.message"},"payload":{"event":{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","message_id":"m%d","message":{"text":"hi"}}}}`, i, i))
		}
		frames = append(frames, `{"metadata":{"message_type":"revocation"},"payload":{"subscription":{"status":"authorization_revoked"}}}`)
		client := serveFramesInBubble(t, frames...)
		events, err := client.Connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		emitted := 1 + notifications + 1 // channel ready, notifications, revocation
		wantDropped := uint64(emitted - defaultBuffer)
		var got []twitch.Event
		for event := range events {
			got = append(got, event)
		}
		if len(got) != defaultBuffer || client.DroppedEvents() != wantDropped {
			t.Fatalf("read %d events, dropped %d; want %d read, %d dropped", len(got), client.DroppedEvents(), defaultBuffer, wantDropped)
		}
		if first, want := got[0].Message.ID, fmt.Sprintf("m%d", emitted-defaultBuffer-1); first != want {
			t.Fatalf("oldest kept event = %q (kind %v), want message %s: the newest events must survive", first, got[0].Kind, want)
		}
		if last := got[len(got)-1]; last.Kind != twitch.EventError || !twitch.IsAuthError(last.Err) {
			t.Fatalf("newest kept event = %+v, want the revocation error", last)
		}
	})
}

func TestCloseDuringActiveHandoverStopsAllWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		subscriber := newRecordingSubscriber()
		handoverDialed := make(chan struct{})
		var endpoint string
		ctx := t.Context()
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			if r.URL.Path == "/next" {
				close(handoverDialed)
				_, _, _ = socket.Read(ctx) // hold replacement open without welcome
				return
			}
			socket.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"session","keepalive_timeout_seconds":10}}}`))
			select {
			case <-subscriber.all:
			case <-ctx.Done():
				return
			}
			data := fmt.Sprintf(`{"metadata":{"message_type":"session_reconnect"},"payload":{"session":{"reconnect_url":%q}}}`, endpoint+"/next")
			socket.Write(ctx, websocket.MessageText, []byte(data))
			_, _, _ = socket.Read(ctx)
		}))
		network := server.Client()
		endpoint = "ws" + strings.TrimPrefix(server.URL, "http")
		client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: subscriber, Channels: []Channel{{"alpha", "1"}}, URL: endpoint + "/ws", HTTPClient: network})
		if err != nil {
			t.Fatal(err)
		}
		events, err := client.Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		<-handoverDialed
		synctest.Wait()
		if err := client.Close(); err != nil {
			t.Fatalf("Close() = %v", err)
		}
		for range events {
		}
		client.mu.Lock()
		sockets, lease := len(client.sockets), client.lease
		client.mu.Unlock()
		if sockets != 0 || lease != nil {
			t.Fatalf("after Close: sockets=%d lease=%v, want 0 and nil", sockets, lease)
		}
	})
}

func TestDialReplacementCanceledRemovesSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			socket.Write(ctx, websocket.MessageText, []byte(`{"metadata":{"message_type":"session_welcome"},"payload":{"session":{"id":"next","keepalive_timeout_seconds":10}}}`))
			_, _, _ = socket.Read(ctx)
		}))
		network := server.Client()
		endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
		client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: endpoint, HTTPClient: network})
		if err != nil {
			t.Fatal(err)
		}
		dialCtx, cancel := context.WithCancel(ctx)
		handover := make(chan readResult)
		go client.dialReplacement(dialCtx, endpoint, handover)
		synctest.Wait()
		client.mu.Lock()
		before := len(client.sockets)
		client.mu.Unlock()
		if before != 1 {
			t.Fatalf("dialReplacement tracked %d sockets before cancel, want 1", before)
		}
		cancel()
		synctest.Wait()
		client.mu.Lock()
		sockets := len(client.sockets)
		client.mu.Unlock()
		if sockets != 0 {
			t.Fatalf("canceled dialReplacement left %d tracked sockets", sockets)
		}
	})
}

func TestWelcomeCancelAndDecodeError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			if r.URL.Path == "/bad" {
				socket.Write(ctx, websocket.MessageText, []byte("not-json-s3cr3t"))
				_, _, _ = socket.Read(ctx)
				return
			}
			_, _, _ = socket.Read(ctx)
		}))
		network := server.Client()
		endpoint := "ws" + strings.TrimPrefix(server.URL, "http")
		client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: []Channel{{"alpha", "1"}}, URL: endpoint, HTTPClient: network})
		if err != nil {
			t.Fatal(err)
		}
		_, _, badErr := client.welcome(ctx, endpoint+"/bad")
		var syntaxErr *json.SyntaxError
		if badErr == nil || badErr.Error() != "EventSub welcome missing or invalid" || !errors.As(badErr, &syntaxErr) || strings.Contains(badErr.Error(), "s3cr3t") {
			t.Fatalf("bad welcome err = %v, want safe error wrapping json.SyntaxError", badErr)
		}
		cancelCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, _, err := client.welcome(cancelCtx, endpoint+"/hold")
			done <- err
		}()
		synctest.Wait()
		cancel()
		if got := <-done; !errors.Is(got, context.Canceled) {
			t.Fatalf("canceled welcome err = %v, want context.Canceled", got)
		}
	})
}

func TestRevocationSanitizesStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := serveFramesInBubble(t, `{"metadata":{"message_type":"revocation"},"payload":{"subscription":{"status":"authorization_revoked\u001b[31m\r\n"}}}`)
		events, err := client.Connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		var got error
		for event := range events {
			if event.Kind == twitch.EventError {
				got = event.Err
			}
		}
		if !twitch.IsAuthError(got) || strings.ContainsAny(got.Error(), "\x1b\r\n") || !strings.Contains(got.Error(), "(authorization_revoked[31m)") {
			t.Fatalf("revocation err = %q, want sanitized auth error", got)
		}
	})
}

func TestEventSubSharesAccountChannelLimitBeforeOpeningSocket(t *testing.T) {
	quota := sendquota.NewStore(t.TempDir(), nil)
	ircChannels := make([]string, 75)
	for i := range ircChannels {
		ircChannels[i] = fmt.Sprintf("irc%d", i)
	}
	ircLease, err := quota.ReserveChannels(context.Background(), "fixture", ircChannels)
	if err != nil {
		t.Fatal(err)
	}
	defer ircLease.Close()
	channels := make([]Channel, 26)
	for i := range channels {
		channels[i] = Channel{Login: fmt.Sprintf("eventsub%d", i), ID: fmt.Sprint(i + 1)}
	}
	client, err := NewClient(Config{AccountLogin: "fixture", UserID: "user", Subscriber: newRecordingSubscriber(), Channels: channels, URL: "ws://127.0.0.1:1", Quota: quota})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Connect(context.Background()); !errors.Is(err, sendquota.ErrChannelLimit) {
		t.Fatalf("account union exceeded without veto: %v", err)
	}
}
