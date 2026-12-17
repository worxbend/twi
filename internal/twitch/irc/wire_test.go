package irc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// replyIDCase is one reply-parent-msg-id and whether a check accepts it.
type replyIDCase struct {
	name   string
	id     string
	accept bool
}

// TestProducerReplyIdentifierRules pins the producer's reply-id rule before
// NET-014 moves it into wire.go: valid UTF-8, at most 512 bytes, none of
// space ; \ tab CR LF, and no unicode.IsControl rune. An empty id means "not a
// reply" and passes.
func TestProducerReplyIdentifierRules(t *testing.T) {
	t.Parallel()
	cases := []replyIDCase{
		{name: "empty", id: "", accept: true},
		{name: "plain", id: "parent-1", accept: true},
		{name: "512 bytes", id: strings.Repeat("a", 512), accept: true},
		{name: "non-ASCII letters", id: "родитель-1", accept: true},
		{name: "513 bytes", id: strings.Repeat("a", 513)},
		{name: "invalid UTF-8", id: string([]byte{'a', 0xff})},
		{name: "space", id: "a b"},
		{name: "semicolon", id: "a;b"},
		{name: "backslash", id: `a\b`},
		{name: "tab", id: "a\tb"},
		{name: "CR", id: "a\rb"},
		{name: "LF", id: "a\nb"},
		{name: "NUL", id: "a\x00b"},
		{name: "DEL", id: "a\x7fb"},
		{name: "C1 control", id: "a\u0085b"},
	}
	for _, tc := range cases {
		err := validateProducerWire(twitch.OutboundMessage{Channel: "alpha", Text: "hello", ReplyToMessageID: tc.id})
		if tc.accept && err != nil {
			t.Errorf("%s: rejected %q: %v", tc.name, tc.id, err)
		}
		if !tc.accept && (err == nil || err.Error() != "invalid IRC reply identifier") {
			t.Errorf("%s: %q: err=%v, want invalid IRC reply identifier", tc.name, tc.id, err)
		}
	}
}

// scriptedProducer returns a producer dialed to an in-memory server. The
// server records every line it reads and, after NICK, writes reply.
func scriptedProducer(t *testing.T, reply string) (*Producer, <-chan string) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	lines := make(chan string, 8)
	go func() {
		reader := bufio.NewReader(server)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			lines <- line
			if strings.HasPrefix(line, "NICK ") {
				_, _ = server.Write([]byte(reply))
			}
		}
	}()
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return "fake" }, Dial: func(context.Context) (net.Conn, error) { return client, nil }, ReserveAuth: func(context.Context, string) error { return nil }, ReserveJoin: func(context.Context, string) error { return nil }, ReserveChannels: func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = producer.Close() })
	return producer, lines
}

// TestProducerRegistrationLines pins the producer's registration: tags and
// commands, never membership.
func TestProducerRegistrationLines(t *testing.T) {
	t.Parallel()
	producer, lines := scriptedProducer(t, ":tmi.twitch.tv 001 bot :Welcome\r\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := producer.connect(ctx, "oauth:fake"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CAP REQ :twitch.tv/tags twitch.tv/commands\r\n", "PASS oauth:fake\r\n", "NICK bot\r\n"} {
		if got := <-lines; got != want {
			t.Fatalf("registration line=%q want %q", got, want)
		}
	}
}

// TestProducerAuthNoticeDetection pins how the producer reads an auth NOTICE:
// it reads the trailing parameter with the same isAuthNoticeText rule as the
// chat client. "Login unsuccessful" used to be missed, so a server that kept
// the socket open left connect waiting for ctx (NET-014 step 1).
func TestProducerAuthNoticeDetection(t *testing.T) {
	t.Parallel()
	cases := map[string]error{
		"Login authentication failed": twitch.ErrAuthFailed,
		"Improperly formatted auth":   twitch.ErrAuthFailed,
		"Login unsuccessful":          twitch.ErrAuthFailed,
	}
	for text, want := range cases {
		producer, _ := scriptedProducer(t, ":tmi.twitch.tv NOTICE * :"+text+"\r\n")
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := producer.connect(ctx, "oauth:fake")
		cancel()
		if !errors.Is(err, want) {
			t.Errorf("NOTICE %q: connect err=%v, want %v", text, err, want)
		}
	}
}

// TestManagedSessionReplyIdentifierRules pins managedSession.Reply to the
// producer's strict rule (NET-003, T-032). It used to queue invalid UTF-8, ids
// over 512 bytes and C1 controls, and to close the whole session on the ids it
// did reject. A reply also needs a parent, so an empty id is refused. A
// refused id returns an error, queues nothing and leaves the session up.
func TestManagedSessionReplyIdentifierRules(t *testing.T) {
	t.Parallel()
	cases := []replyIDCase{
		{name: "plain", id: "parent-1", accept: true},
		{name: "512 bytes", id: strings.Repeat("a", 512), accept: true},
		{name: "513 bytes", id: strings.Repeat("a", 513)},
		{name: "invalid UTF-8", id: string([]byte{'a', 0xff})},
		{name: "C1 control", id: "a\u0085b"},
		{name: "empty", id: ""},
		{name: "space", id: "a b"},
		{name: "semicolon", id: "a;b"},
		{name: "backslash", id: `a\b`},
		{name: "tab", id: "a\tb"},
		{name: "CR", id: "a\rb"},
		{name: "LF", id: "a\nb"},
		{name: "NUL", id: "a\x00b"},
		{name: "unit separator", id: "a\x1fb"},
		{name: "DEL", id: "a\x7fb"},
	}
	for _, tc := range cases {
		session := newManagedSession("viewer", "oauth:test-token", nil, nil, nil)
		session.registered = true
		err := session.Reply("alpha", tc.id, "hi")
		failed := session.terminal != nil
		queued := len(session.outgoing) == 1
		if tc.accept && (err != nil || failed || !queued) {
			t.Errorf("%s: %q: err=%v failed=%v queued=%v, want queued", tc.name, tc.id, err, failed, queued)
		}
		if !tc.accept && (err == nil || failed || queued) {
			t.Errorf("%s: %q: err=%v failed=%v queued=%v, want an error and the session up", tc.name, tc.id, err, failed, queued)
		}
	}
}

// shortWriter accepts at most limit bytes per call and reports no error.
type shortWriter struct {
	limit int
	got   strings.Builder
}

func (w *shortWriter) Write(p []byte) (int, error) {
	n := min(len(p), w.limit)
	w.got.Write(p[:n])
	return n, nil
}

func TestWriteLine(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		limit   int
		want    string
		wantErr error
	}{
		{name: "whole line gets its CRLF", limit: 64, want: "PING :twi\r\n"},
		{name: "silent short write is an error", limit: 4, want: "PING", wantErr: io.ErrShortWrite},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := &shortWriter{limit: tt.limit}
			err := writeLine(w, "PING :twi")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("writeLine error = %v, want %v", err, tt.wantErr)
			}
			if got := w.got.String(); got != tt.want {
				t.Fatalf("wrote %q, want %q", got, tt.want)
			}
		})
	}
}

// TestDialTLSAddrBoundsStalledHandshake verifies that dialTLSAddr (used by
// dialTwitchIRC) bounds a stalled TLS handshake to timeout and still honors
// an earlier caller context deadline.
func TestDialTLSAddrBoundsStalledHandshake(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 4)
	t.Cleanup(func() {
		_ = listener.Close()
		for {
			select {
			case conn := <-accepted:
				_ = conn.Close()
			default:
				return
			}
		}
	})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()

	t.Run("bounds stalled TLS handshake by dial timeout", func(t *testing.T) {
		started := time.Now()
		conn, err := dialTLSAddr(context.Background(), listener.Addr().String(), 60*time.Millisecond)
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("dialTLSAddr err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Fatalf("dialTLSAddr took %s, expected prompt timeout", elapsed)
		}
	})

	t.Run("respects earlier caller deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		started := time.Now()
		conn, err := dialTLSAddr(ctx, listener.Addr().String(), 5*time.Second)
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("dialTLSAddr err = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Fatalf("dialTLSAddr took %s, did not respect earlier caller deadline", elapsed)
		}
	})
}
