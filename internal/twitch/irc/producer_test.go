package irc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// TestMain points XDG_STATE_HOME at a throwaway directory for the whole
// package. Client.Connect reserves channel leases through sendquota with no
// injection seam, so without this the client tests write lease files under
// the developer's or CI runner's real ~/.local/state/twi (TEST-029).
func TestMain(m *testing.M) {
	os.Exit(runWithTempStateHome(m))
}

func runWithTempStateHome(m *testing.M) int {
	stateDir, err := os.MkdirTemp("", "irc-test-state-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create test state dir:", err)
		return 1
	}
	defer os.RemoveAll(stateDir)
	if err := os.Setenv("XDG_STATE_HOME", stateDir); err != nil {
		fmt.Fprintln(os.Stderr, "set XDG_STATE_HOME:", err)
		return 1
	}
	return m.Run()
}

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
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake-token" }, Dial: func(context.Context) (net.Conn, error) { return client, nil }, ReserveAuth: func(context.Context, string) error { return nil }, ReserveJoin: func(context.Context, string) error { return nil }, Lease: func(context.Context, string) (*sendquota.ChannelLease, error) { return nil, nil }})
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
func TestProducerDoesNotTrustRoomstateInsideChatText(t *testing.T) {
	t.Parallel()
	command, _ := producerCommand(":user!u@h PRIVMSG #alpha :pretend ROOMSTATE #beta")
	if command != "PRIVMSG" {
		t.Fatalf("command=%s", command)
	}
}

func TestProducerWireBoundaryRejectsInjectionBeforeDial(t *testing.T) {
	t.Parallel()
	dialed := false
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake" }, Dial: func(context.Context) (net.Conn, error) { dialed = true; return nil, nil }, ReserveAuth: func(context.Context, string) error { return nil }, ReserveJoin: func(context.Context, string) error { return nil }, Lease: func(context.Context, string) (*sendquota.ChannelLease, error) { return nil, nil }})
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
	noLease := func(context.Context, string) (*sendquota.ChannelLease, error) { return nil, nil }
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake-token" }, Dial: dial, ReserveAuth: allow, ReserveJoin: allow, Lease: noLease})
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
