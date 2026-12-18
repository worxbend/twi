package irc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

func TestProducerWritesActionBeforeReturningAndClosing(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	written := make(chan string, 1)
	completed := make(chan struct{})
	go func() {
		defer server.Close()
		defer close(completed)
		reader := bufio.NewReader(server)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if strings.HasPrefix(line, "NICK ") {
				_, _ = server.Write([]byte(":tmi.twitch.tv 001 bot :Welcome\r\n"))
			}
			if strings.HasPrefix(line, "JOIN ") {
				_, _ = server.Write([]byte("@room-id=123 :tmi.twitch.tv ROOMSTATE #alpha\r\n"))
			}
			if strings.Contains(line, "PRIVMSG") {
				written <- line
			}
		}
	}()
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake-token" }, Dial: func(context.Context) (net.Conn, error) { return client, nil }, ReserveAuth: func(context.Context, string) error { return nil }, ReserveJoin: func(context.Context, string) error { return nil }, ReserveChannels: func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := producer.Send(ctx, twitch.OutboundMessage{Channel: "alpha", Text: " waves ", Action: true, ReplyToMessageID: "parent"}); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-written:
		if line != "@reply-parent-msg-id=parent PRIVMSG #alpha :\x01ACTION  waves \x01" {
			t.Fatalf("wire=%q", line)
		}
	case <-ctx.Done():
		t.Fatal("Send returned before synchronous write")
	}
	if err := producer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-completed:
	case <-ctx.Done():
		t.Fatal("close leaked IRC reader")
	}
}

// TestProducerReadsServerLinesWithTheSharedParser: ROOMSTATE inside chat
// text answers no JOIN, a line the parser rejects is skipped without ending
// the session, and a real ROOMSTATE answers its room.
func TestProducerReadsServerLinesWithTheSharedParser(t *testing.T) {
	t.Parallel()
	session := &producerSession{rooms: map[string]*producerRoom{"beta": {answered: make(chan struct{})}}}
	for _, line := range append([]string{":user!u@h PRIVMSG #alpha :pretend ROOMSTATE #beta"}, malformedProbeLines...) {
		if !(&Producer{}).handleServerLine(session, line) {
			t.Fatalf("handleServerLine(%q) ended the session", line)
		}
	}
	if session.rooms["beta"].isAnswered() {
		t.Fatal("ROOMSTATE inside chat text answered the JOIN")
	}
	if !(&Producer{}).handleServerLine(session, "@room-id=2 :tmi.twitch.tv ROOMSTATE #Beta") || !session.rooms["beta"].isAnswered() {
		t.Fatal("ROOMSTATE did not answer the JOIN")
	}
}

// TestProducerSendsPastMalformedLines: malformed lines between JOIN and
// ROOMSTATE do not stop the reader, so the Send still lands.
func TestProducerSendsPastMalformedLines(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	lines := serveProducerConn(t, server, strings.Join(malformedProbeLines, "\r\n")+"\r\n@room-id=1 :tmi.twitch.tv ROOMSTATE #alpha\r\n")
	producer := newDialProducer(t, func(context.Context) (net.Conn, error) { return client, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := producer.Send(ctx, twitch.OutboundMessage{Channel: "alpha", Text: "hello"}); err != nil {
		t.Fatalf("Send after malformed lines = %v", err)
	}
	for line := range lines {
		if line == "PRIVMSG #alpha :hello" {
			return
		}
	}
}

func TestProducerWireBoundaryRejectsInjectionBeforeDial(t *testing.T) {
	t.Parallel()
	dialed := false
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake" }, Dial: func(context.Context) (net.Conn, error) { dialed = true; return nil, nil }, ReserveAuth: func(context.Context, string) error { return nil }, ReserveJoin: func(context.Context, string) error { return nil }, ReserveChannels: func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	cases := []twitch.OutboundMessage{{Channel: "alpha", Text: "hello\r\nPRIVMSG #other :injected"}, {Channel: "alpha", Text: "nul\x00body"}, {Channel: "alpha", Text: string([]byte{0xff})}, {Channel: "alpha", Text: strings.Repeat("a", 501)}, {Channel: "alpha", Text: strings.Repeat("a", 492), Action: true}, {Channel: "alpha", Text: "hello", ReplyToMessageID: "parent;other=tag"}}
	for _, message := range cases {
		if err := producer.Send(context.Background(), message); err == nil {
			t.Fatalf("unsafe wire accepted=%+v", message)
		}
	}
	if dialed {
		t.Fatal("invalid wire input opened connection")
	}
}

var errJoinWrite = errors.New("join write failed")

// failJoinWriteConn fails every JOIN write, like a write that hit its
// deadline, and passes every other write through.
type failJoinWriteConn struct{ net.Conn }

func (c failJoinWriteConn) Write(line []byte) (int, error) {
	if bytes.HasPrefix(line, []byte("JOIN ")) {
		return 0, errJoinWrite
	}
	return c.Conn.Write(line)
}

// serveProducerConn plays Twitch on server: it welcomes the producer after
// NICK and answers each JOIN with joinReply (nothing when empty). Every line
// it reads goes to the returned channel.
func serveProducerConn(t *testing.T, server net.Conn, joinReply string) <-chan string {
	t.Helper()
	lines := make(chan string, 32)
	go func() {
		defer server.Close()
		reader := bufio.NewReader(server)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\r\n")
			lines <- line
			switch {
			case strings.HasPrefix(line, "NICK "):
				_, _ = server.Write([]byte(":tmi.twitch.tv 001 bot :Welcome\r\n"))
			case strings.HasPrefix(line, "JOIN ") && joinReply != "":
				_, _ = server.Write([]byte(joinReply))
			}
		}
	}()
	return lines
}

// newDialProducer returns a producer that dials with dial and reserves
// nothing.
func newDialProducer(t *testing.T, dial func(context.Context) (net.Conn, error)) *Producer {
	t.Helper()
	allow := func(context.Context, string) error { return nil }
	noLease := func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake-token" }, Dial: dial, ReserveAuth: allow, ReserveJoin: allow, ReserveChannels: noLease})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close() })
	return producer
}

// countLines drains the lines already received and counts those with prefix.
func countLines(lines <-chan string, prefix string) int {
	count := 0
	for {
		select {
		case line := <-lines:
			if strings.HasPrefix(line, prefix) {
				count++
			}
		default:
			return count
		}
	}
}

// TestProducerRejoinsAfterAFailedJoinWrite pins NET-013: a JOIN write that
// fails must not leave a room the next Send waits on forever. The failed
// write ends the session (a timed-out TLS write corrupts the connection), so
// the next Send dials again, writes JOIN again and delivers.
func TestProducerRejoinsAfterAFailedJoinWrite(t *testing.T) {
	t.Parallel()
	const roomState = "@room-id=1 :tmi.twitch.tv ROOMSTATE #alpha\r\n"
	firstClient, firstServer := net.Pipe()
	secondClient, secondServer := net.Pipe()
	serveProducerConn(t, firstServer, roomState)
	secondLines := serveProducerConn(t, secondServer, roomState)
	conns := []net.Conn{failJoinWriteConn{firstClient}, secondClient}
	producer := newDialProducer(t, func(context.Context) (net.Conn, error) {
		conn := conns[0]
		conns = conns[1:]
		return conn, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	message := twitch.OutboundMessage{Channel: "alpha", Text: "hello"}

	if err := producer.Send(ctx, message); !errors.Is(err, errJoinWrite) {
		t.Fatalf("first Send err=%v, want the JOIN write error", err)
	}
	if err := producer.Send(ctx, message); err != nil {
		t.Fatalf("second Send err=%v, want delivery after a fresh JOIN", err)
	}

	var written []string
	for len(written) < 2 {
		select {
		case line := <-secondLines:
			if strings.HasPrefix(line, "JOIN ") || strings.HasPrefix(line, "PRIVMSG ") {
				written = append(written, line)
			}
		case <-ctx.Done():
			t.Fatalf("second connection wrote %q, want JOIN then PRIVMSG", written)
		}
	}
	if written[0] != "JOIN #alpha" || written[1] != "PRIVMSG #alpha :hello" {
		t.Fatalf("second connection wrote %q, want JOIN then PRIVMSG", written)
	}
}

// TestProducerFailsFastWhenTwitchRefusesTheJoin pins NET-013: a tagged NOTICE
// for a room still waiting on ROOMSTATE fails that Send at once with a
// JoinRefusedError, and the next Send joins again instead of reusing the
// refused room.
func TestProducerFailsFastWhenTwitchRefusesTheJoin(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	lines := serveProducerConn(t, server, "@msg-id=msg_channel_suspended :tmi.twitch.tv NOTICE #alpha :This channel has been suspended.\r\n")
	producer := newDialProducer(t, func(context.Context) (net.Conn, error) { return client, nil })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	message := twitch.OutboundMessage{Channel: "alpha", Text: "hello"}

	for attempt := 1; attempt <= 2; attempt++ {
		err := producer.Send(ctx, message)
		var refused *JoinRefusedError
		if !errors.As(err, &refused) || refused.Channel != "alpha" || refused.Notice != "msg_channel_suspended" {
			t.Fatalf("Send %d err=%v, want JoinRefusedError for #alpha msg_channel_suspended", attempt, err)
		}
	}
	if joins := countLines(lines, "JOIN "); joins != 2 {
		t.Fatalf("server saw %d JOINs, want 2 (a refused room is forgotten)", joins)
	}
}

// TestProducerForgetsARoomTwitchNeverConfirms pins NET-013: a JOIN that gets
// neither ROOMSTATE nor a NOTICE fails after roomReadyTimeout even when the
// caller allows longer, and the next Send writes JOIN again.
func TestProducerForgetsARoomTwitchNeverConfirms(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		lines := serveProducerConn(t, server, "")
		producer := newDialProducer(t, func(context.Context) (net.Conn, error) { return client, nil })
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		message := twitch.OutboundMessage{Channel: "alpha", Text: "hello"}

		for attempt := 1; attempt <= 2; attempt++ {
			started := time.Now()
			err := producer.Send(ctx, message)
			if waited := time.Since(started); !errors.Is(err, context.DeadlineExceeded) || waited != roomReadyTimeout {
				t.Fatalf("Send %d err=%v after %s, want DeadlineExceeded after %s", attempt, err, waited, roomReadyTimeout)
			}
		}
		synctest.Wait()
		if joins := countLines(lines, "JOIN "); joins != 2 {
			t.Fatalf("server saw %d JOINs, want 2 (a timed-out room is forgotten)", joins)
		}
	})
}

type deadlineInspectConn struct {
	net.Conn
	writeDeadline time.Time
	writeErr      error
	readErr       error
	readReady     <-chan struct{}
}

func (c *deadlineInspectConn) SetWriteDeadline(t time.Time) error {
	c.writeDeadline = t
	if c.writeErr != nil {
		return c.writeErr
	}
	return c.Conn.SetWriteDeadline(t)
}

func (c *deadlineInspectConn) SetReadDeadline(t time.Time) error {
	if c.readReady != nil {
		<-c.readReady
	}
	if c.readErr != nil {
		return c.readErr
	}
	return c.Conn.SetReadDeadline(t)
}

func TestProducerWriteClampsLongDeadlineAndChecksSetDeadlineError(t *testing.T) {
	t.Parallel()
	t.Run("long caller deadline is clamped to writeTimeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			go func() {
				_, _ = bufio.NewReader(server).ReadString('\n')
			}()
			inspected := &deadlineInspectConn{Conn: client}
			ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
			defer cancel()
			start := time.Now()
			if err := (&Producer{}).write(ctx, &producerSession{conn: inspected}, "PING :twi"); err != nil {
				t.Fatalf("write err = %v", err)
			}
			if got, want := inspected.writeDeadline.Sub(start), writeTimeout; got != want {
				t.Fatalf("write deadline offset = %s, want %s", got, want)
			}
		})
	})

	t.Run("short caller deadline tightens write deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			go func() {
				_, _ = bufio.NewReader(server).ReadString('\n')
			}()
			inspected := &deadlineInspectConn{Conn: client}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			start := time.Now()
			if err := (&Producer{}).write(ctx, &producerSession{conn: inspected}, "PING :twi"); err != nil {
				t.Fatalf("write err = %v", err)
			}
			if got, want := inspected.writeDeadline.Sub(start), 2*time.Second; got != want {
				t.Fatalf("write deadline offset = %s, want %s", got, want)
			}
		})
	})

	t.Run("SetWriteDeadline error returns safe write error", func(t *testing.T) {
		t.Parallel()
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		wantErr := errors.New("deadline failed")
		inspected := &deadlineInspectConn{Conn: client, writeErr: wantErr}
		err := (&Producer{}).write(context.Background(), &producerSession{conn: inspected}, "PING :twi")
		if !errors.Is(err, wantErr) || err.Error() != "IRC write outcome unknown" {
			t.Fatalf("write err = %v, want safe error wrapping %v", err, wantErr)
		}
	})
}

func TestProducerReadSessionReportsSetReadDeadlineError(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	ready := servePreRegistration(server, nil)
	wantErr := errors.New("read deadline failed")
	producer := newDialProducer(t, func(context.Context) (net.Conn, error) {
		return &deadlineInspectConn{Conn: client, readReady: ready, readErr: wantErr}, nil
	})
	err := producer.Send(context.Background(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Send err = %v, want wrapped %v", err, wantErr)
	}
}

type failPongWriteConn struct{ net.Conn }

func (c failPongWriteConn) Write(line []byte) (int, error) {
	if bytes.HasPrefix(line, []byte("PONG ")) {
		return 0, errors.New("pong write failed")
	}
	return c.Conn.Write(line)
}

func TestProducerRedialsAfterFailedPongAndReconnect(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		trigger  string
		failPong bool
	}{
		{name: "failed PONG write", trigger: "PING :tmi.twitch.tv\r\n", failPong: true},
		{name: "server RECONNECT", trigger: ":tmi.twitch.tv RECONNECT\r\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertProducerRedialsOnTrigger(t, tc.name, tc.trigger, tc.failPong)
		})
	}
}

func assertProducerRedialsOnTrigger(t *testing.T, name, trigger string, failPong bool) {
	t.Helper()
	const roomState = "@room-id=1 :tmi.twitch.tv ROOMSTATE #alpha\r\n"
	firstClient, firstServer := net.Pipe()
	secondClient, secondServer := net.Pipe()
	serveProducerConn(t, firstServer, roomState)
	secondLines := serveProducerConn(t, secondServer, roomState)
	firstConn := net.Conn(firstClient)
	if failPong {
		firstConn = failPongWriteConn{firstClient}
	}
	conns := []net.Conn{firstConn, secondClient}
	var dials atomic.Int32
	producer := newDialProducer(t, func(context.Context) (net.Conn, error) {
		return conns[int(dials.Add(1))-1], nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := producer.Send(ctx, twitch.OutboundMessage{Channel: "alpha", Text: "first"}); err != nil {
		t.Fatalf("first Send err = %v", err)
	}
	producer.mu.Lock()
	firstDone := producer.session.done
	producer.mu.Unlock()
	if _, err := firstServer.Write([]byte(trigger)); err != nil {
		t.Fatalf("write trigger err = %v", err)
	}
	select {
	case <-firstDone:
	case <-ctx.Done():
		t.Fatalf("session stayed open after %s", name)
	}
	if err := producer.Send(ctx, twitch.OutboundMessage{Channel: "alpha", Text: "second"}); err != nil {
		t.Fatalf("second Send err = %v", err)
	}
	if dials.Load() != 2 {
		t.Fatalf("dials = %d, want 2", dials.Load())
	}
	for {
		select {
		case line := <-secondLines:
			if line == "PRIVMSG #alpha :second" {
				return
			}
		case <-ctx.Done():
			t.Fatal("second Send never wrote to replacement connection")
		}
	}
}

func TestProducerRejectsBareAndSeparatorTokensBeforeDial(t *testing.T) {
	t.Parallel()
	cases := []string{"", "   ", "oauth:", "OAUTH:", "  oauth:  ", "oauth:abc def", "abc def", "oauth:a,b", "oauth:a:b"}
	for _, raw := range cases {
		t.Run("token_"+raw, func(t *testing.T) {
			t.Parallel()
			dialed := false
			allow := func(context.Context, string) error { return nil }
			noLease := func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }
			producer, err := NewProducer(context.Background(), ProducerConfig{
				Login:           "bot",
				Token:           func() string { return raw },
				Dial:            func(context.Context) (net.Conn, error) { dialed = true; return nil, errors.New("must not dial") },
				ReserveAuth:     allow,
				ReserveJoin:     allow,
				ReserveChannels: noLease,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer producer.Close()
			err = producer.Send(context.Background(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
			if !errors.Is(err, twitch.ErrAuthFailed) {
				t.Fatalf("Send(%q) err = %v, want twitch.ErrAuthFailed", raw, err)
			}
			if dialed {
				t.Fatalf("invalid token %q opened a connection", raw)
			}
		})
	}
}

func TestProducerLeaseWatcherClosesSessionOnLeaseErrorAndJoinsOnClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		store := sendquota.NewStore(root, nil)
		client, server := net.Pipe()
		serveProducerConn(t, server, "@room-id=1 :tmi.twitch.tv ROOMSTATE #alpha\r\n")
		allow := func(context.Context, string) error { return nil }
		producer, err := NewProducer(t.Context(), ProducerConfig{
			Login:           "bot",
			Token:           func() string { return "fake-token" },
			Dial:            func(context.Context) (net.Conn, error) { return client, nil },
			ReserveAuth:     allow,
			ReserveJoin:     allow,
			ReserveChannels: store.ReserveChannels,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer producer.Close()

		if err := producer.Send(t.Context(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"}); err != nil {
			t.Fatalf("Send err = %v", err)
		}
		producer.mu.Lock()
		sessionDone := producer.session.done
		producer.mu.Unlock()

		// Remove the lease store directory so the next heartbeat fails and emits
		// on ChannelLease.Errors().
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(5 * time.Second)
		synctest.Wait()
		select {
		case <-sessionDone:
		default:
			t.Fatal("producer session stayed open after ChannelLease error")
		}
	})
}
