package irc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

var (
	errDialSentinel = errors.New("dial sentinel")
	errReadSentinel = errors.New("read sentinel")
)

// TestProducerDialErrorKeepsCauseWithoutToken pins NET-009: a failed dial
// keeps its cause for errors.Is and never prints the token.
func TestProducerDialErrorKeepsCauseWithoutToken(t *testing.T) {
	t.Parallel()
	const token = "s3cr3t-producer-token"
	dial := func(context.Context) (net.Conn, error) {
		return nil, fmt.Errorf("dial oauth:%s: %w", token, errDialSentinel)
	}
	producer, err := NewProducer(context.Background(), ProducerConfig{Login: "bot", Token: func() string { return token }, Dial: dial, ReserveAuth: func(context.Context, string) error { return nil }, ReserveJoin: func(context.Context, string) error { return nil }, ReserveChannels: func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()

	err = producer.Send(context.Background(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})

	if !errors.Is(err, errDialSentinel) {
		t.Fatalf("Send error = %v, want errors.Is to reach the dial sentinel", err)
	}
	if strings.Contains(fmt.Sprintf("%+v", err), token) {
		t.Fatalf("Send error text leaked the token: %v", err)
	}
}

// TestProducerWriteErrorKeepsCause pins NET-009 for the write path: the
// fixed "outcome unknown" message stays, and the I/O cause stays reachable.
func TestProducerWriteErrorKeepsCause(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	_ = server.Close()
	defer client.Close()
	producer := &Producer{}

	err := producer.write(context.Background(), &producerSession{conn: client}, "PRIVMSG #alpha :hello")

	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error = %v, want errors.Is to reach io.ErrClosedPipe", err)
	}
	if err.Error() != "IRC write outcome unknown" {
		t.Fatalf("write error text = %q, want the fixed message", err.Error())
	}
}

// hangupPipeConn is a net.Pipe end whose read deadlines always succeed.
// net.Pipe rejects SetReadDeadline once the peer has closed, which a TCP
// socket does not, so a server that hangs up before the producer's read loop
// starts would otherwise surface io.ErrClosedPipe instead of the read outcome
// under test.
type hangupPipeConn struct{ net.Conn }

func (hangupPipeConn) SetReadDeadline(time.Time) error { return nil }

type errReadConn struct {
	hangupPipeConn
	ready   <-chan struct{}
	readErr error
}

func (c errReadConn) Read([]byte) (int, error) {
	if c.ready != nil {
		<-c.ready
	}
	return 0, c.readErr
}

// servePreRegistration reads CAP/PASS/NICK then runs reply before closing server.
func servePreRegistration(server net.Conn, reply func(net.Conn)) <-chan struct{} {
	registered := make(chan struct{})
	go func() {
		defer server.Close()
		reader := bufio.NewReader(server)
		for range 3 {
			if _, err := reader.ReadString('\n'); err != nil {
				close(registered)
				return
			}
		}
		close(registered)
		if reply != nil {
			reply(server)
		}
	}()
	return registered
}

func TestProducerPrematureDisconnectIsTransientNotAuthFailed(t *testing.T) {
	t.Parallel()
	t.Run("premature EOF", func(t *testing.T) {
		t.Parallel()
		client, server := net.Pipe()
		servePreRegistration(server, nil)
		producer := newDialProducer(t, func(context.Context) (net.Conn, error) { return hangupPipeConn{client}, nil })

		err := producer.Send(context.Background(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
		if err == nil || errors.Is(err, twitch.ErrAuthFailed) || twitch.IsAuthError(err) {
			t.Fatalf("premature EOF err = %v, want transient non-auth error", err)
		}
		if !errors.Is(err, io.EOF) {
			t.Fatalf("premature EOF err = %v, want io.EOF cause", err)
		}
	})

	t.Run("read error before registration", func(t *testing.T) {
		t.Parallel()
		client, server := net.Pipe()
		ready := servePreRegistration(server, nil)
		producer := newDialProducer(t, func(context.Context) (net.Conn, error) {
			return errReadConn{hangupPipeConn: hangupPipeConn{client}, ready: ready, readErr: errReadSentinel}, nil
		})

		err := producer.Send(context.Background(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
		if err == nil || errors.Is(err, twitch.ErrAuthFailed) || twitch.IsAuthError(err) {
			t.Fatalf("read error err = %v, want transient non-auth error", err)
		}
		if !errors.Is(err, errReadSentinel) {
			t.Fatalf("read error err = %v, want errReadSentinel cause", err)
		}
	})

	t.Run("login failure notice", func(t *testing.T) {
		t.Parallel()
		client, server := net.Pipe()
		servePreRegistration(server, func(c net.Conn) {
			_, _ = c.Write([]byte(":tmi.twitch.tv NOTICE * :Login authentication failed\r\n"))
		})
		producer := newDialProducer(t, func(context.Context) (net.Conn, error) { return client, nil })

		err := producer.Send(context.Background(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
		if !errors.Is(err, twitch.ErrAuthFailed) || !twitch.IsAuthError(err) {
			t.Fatalf("auth NOTICE err = %v, want twitch.ErrAuthFailed", err)
		}
	})
}

func TestProducerRejectsControlCharsInTokenBeforeDial(t *testing.T) {
	t.Parallel()
	const marker = "s3cr3t-token-marker"
	cases := []struct {
		name  string
		token string
	}{
		{name: "crlf injection", token: marker + "\r\nPRIVMSG #victim :hi"},
		{name: "trailing lf", token: marker + "\n"},
		{name: "embedded cr", token: marker + "\rbar"},
		{name: "nul control", token: marker + "\x00bar"},
		{name: "c0 bell", token: marker + "\x07bar"},
		{name: "del control", token: marker + "\x7fbar"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dialed := false
			allow := func(context.Context, string) error { return nil }
			noLease := func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }
			producer, err := NewProducer(context.Background(), ProducerConfig{
				Login:           "bot",
				Token:           func() string { return tt.token },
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
				t.Fatalf("Send err = %v, want twitch.ErrAuthFailed", err)
			}
			if dialed {
				t.Fatal("invalid token opened a network connection")
			}
			if strings.Contains(err.Error(), "PRIVMSG") || strings.Contains(err.Error(), marker) {
				t.Fatalf("Send error leaked token content: %q", err.Error())
			}
		})
	}
}

func serveWelcomeUntilClosed(server net.Conn) <-chan struct{} {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer server.Close()
		reader := bufio.NewReader(server)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(strings.TrimSuffix(line, "\r\n"), "NICK ") {
				_, _ = server.Write([]byte(":tmi.twitch.tv 001 bot :Welcome\r\n"))
			}
		}
	}()
	return closed
}

func TestProducerCloseDuringReserveChannelsReleasesLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := sendquota.NewStore(t.TempDir(), nil)
		client, server := net.Pipe()
		serverClosed := serveWelcomeUntilClosed(server)
		entered := make(chan struct{})
		release := make(chan struct{})
		allow := func(context.Context, string) error { return nil }
		producer, err := NewProducer(t.Context(), ProducerConfig{
			Login: "bot", Token: func() string { return "fake-token" },
			Dial:        func(context.Context) (net.Conn, error) { return client, nil },
			ReserveAuth: allow, ReserveJoin: allow,
			ReserveChannels: func(_ context.Context, login string, channels []string) (*sendquota.ChannelLease, error) {
				close(entered)
				<-release
				return store.ReserveChannels(context.Background(), login, channels)
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		sendErr := make(chan error, 1)
		go func() {
			sendErr <- producer.Send(t.Context(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
		}()
		<-entered

		closeErr := make(chan error, 1)
		go func() { closeErr <- producer.Close() }()
		<-serverClosed

		close(release)
		if err := <-sendErr; !errors.Is(err, context.Canceled) {
			t.Fatalf("Send err = %v, want context.Canceled", err)
		}
		if err := <-closeErr; err != nil {
			t.Fatalf("Close err = %v, want nil", err)
		}
		if err := otherRooms(store, "other", 100); err != nil {
			t.Fatalf("100 rooms after raced Close = %v, want raced lease closed", err)
		}
	})
}

func TestProducerCloseCancelsInFlightDialAndReserve(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		blockAuth bool
	}{
		{name: "dial", blockAuth: false},
		{name: "reserve auth", blockAuth: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered := make(chan struct{})
				cfg := ProducerConfig{
					Login:           "bot",
					Token:           func() string { return "fake-token" },
					ReserveAuth:     func(context.Context, string) error { return nil },
					ReserveJoin:     func(context.Context, string) error { return nil },
					ReserveChannels: func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil },
					Dial: func(ctx context.Context) (net.Conn, error) {
						close(entered)
						<-ctx.Done()
						return nil, ctx.Err()
					},
				}
				if tc.blockAuth {
					cfg.ReserveAuth = func(ctx context.Context, _ string) error {
						close(entered)
						<-ctx.Done()
						return ctx.Err()
					}
				}
				producer, err := NewProducer(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				sendErr := make(chan error, 1)
				go func() {
					sendErr <- producer.Send(t.Context(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"})
				}()
				<-entered
				if err := producer.Close(); err != nil {
					t.Fatalf("Close err = %v, want nil", err)
				}
				if err := <-sendErr; !errors.Is(err, context.Canceled) {
					t.Fatalf("Send err = %v, want context.Canceled", err)
				}
			})
		})
	}
}

func TestProducerReadTimeoutClosesSilentConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const readTimeout = 30 * time.Second
		client, server := net.Pipe()
		lines := serveProducerConn(t, server, "@room-id=1 :tmi.twitch.tv ROOMSTATE #alpha\r\n")
		allow := func(context.Context, string) error { return nil }
		noLease := func(context.Context, string, []string) (*sendquota.ChannelLease, error) { return nil, nil }
		producer, err := NewProducer(t.Context(), ProducerConfig{
			Login: "bot", Token: func() string { return "fake-token" },
			Dial:            func(context.Context) (net.Conn, error) { return client, nil },
			ReadTimeout:     readTimeout,
			ReserveAuth:     allow,
			ReserveJoin:     allow,
			ReserveChannels: noLease,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer producer.Close()

		if err := producer.Send(t.Context(), twitch.OutboundMessage{Channel: "alpha", Text: "hello"}); err != nil {
			t.Fatalf("Send err = %v", err)
		}
		synctest.Wait()
		producer.mu.Lock()
		sessionDone := producer.session.done
		producer.mu.Unlock()

		synctest.Sleep(readTimeout)
		select {
		case <-sessionDone:
		default:
			t.Fatal("silent producer session stayed open past ReadTimeout")
		}
		_ = countLines(lines, "PRIVMSG ")
	})
}
