package irc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// serveRoomStates plays Twitch on server: it welcomes the producer after
// NICK, answers JOIN #x with ROOMSTATE #x, and refuses JOIN #refused with a
// tagged NOTICE.
func serveRoomStates(t *testing.T, server net.Conn) {
	t.Helper()
	go func() {
		defer server.Close()
		reader := bufio.NewReader(server)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "NICK "):
				_, _ = server.Write([]byte(":tmi.twitch.tv 001 bot :Welcome\r\n"))
			case line == "JOIN #refused":
				_, _ = server.Write([]byte("@msg-id=msg_banned :tmi.twitch.tv NOTICE #refused :You are banned.\r\n"))
			case strings.HasPrefix(line, "JOIN #"):
				_, _ = fmt.Fprintf(server, "@room-id=1 :tmi.twitch.tv ROOMSTATE #%s\r\n", strings.TrimPrefix(line, "JOIN #"))
			}
		}
	}()
}

// leaseProducer returns a producer whose channel lease comes from store and
// counts how often it opens one.
func leaseProducer(t *testing.T, store *sendquota.Store, opened *atomic.Int32) *Producer {
	t.Helper()
	client, server := net.Pipe()
	serveRoomStates(t, server)
	allow := func(context.Context, string) error { return nil }
	producer, err := NewProducer(context.Background(), ProducerConfig{
		Login: "bot", Token: func() string { return "fake-token" },
		Dial:        func(context.Context) (net.Conn, error) { return client, nil },
		ReserveAuth: allow, ReserveJoin: allow,
		ReserveChannels: func(ctx context.Context, login string, channels []string) (*sendquota.ChannelLease, error) {
			opened.Add(1)
			return store.ReserveChannels(ctx, login, channels)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return producer
}

// otherRooms reserves count more rooms for the producer's account from
// store, as another reader would, and reports the error.
func otherRooms(store *sendquota.Store, prefix string, count int) error {
	channels := make([]string, count)
	for i := range channels {
		channels[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	lease, err := store.ReserveChannels(context.Background(), "bot", channels)
	if err == nil {
		_ = lease.Close()
	}
	return err
}

// TestProducerHoldsOneLeasePerSession pins NET-025: the producer opens one
// channel lease per session and grows it per room, instead of one lease, one
// heartbeat goroutine and one journal rewrite per channel. Both rooms still
// count against the account cap until Close releases them.
func TestProducerHoldsOneLeasePerSession(t *testing.T) {
	store := sendquota.NewStore(t.TempDir(), nil)
	var opened atomic.Int32
	producer := leaseProducer(t, store, &opened)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	for _, channel := range []string{"alpha", "beta"} {
		if err := producer.Send(ctx, twitch.OutboundMessage{Channel: channel, Text: "hello"}); err != nil {
			t.Fatalf("Send to #%s = %v", channel, err)
		}
	}

	if got := opened.Load(); got != 1 {
		t.Fatalf("opened %d leases for two rooms, want 1", got)
	}
	if err := otherRooms(store, "other", 99); !errors.Is(err, sendquota.ErrChannelLimit) {
		t.Fatalf("99 more rooms beside alpha and beta = %v, want ErrChannelLimit", err)
	}
	if err := producer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := otherRooms(store, "other", 100); err != nil {
		t.Fatalf("100 rooms after Close = %v, want the producer's rooms released", err)
	}
}

// TestProducerReleasesARefusedRoomFromItsLease pins that a room Twitch
// refuses leaves the session lease at once, while the session stays open.
func TestProducerReleasesARefusedRoomFromItsLease(t *testing.T) {
	store := sendquota.NewStore(t.TempDir(), nil)
	var opened atomic.Int32
	producer := leaseProducer(t, store, &opened)
	t.Cleanup(func() { _ = producer.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := producer.Send(ctx, twitch.OutboundMessage{Channel: "alpha", Text: "hello"}); err != nil {
		t.Fatal(err)
	}

	err := producer.Send(ctx, twitch.OutboundMessage{Channel: "refused", Text: "hello"})

	var refused *JoinRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("Send to #refused = %v, want JoinRefusedError", err)
	}
	if err := otherRooms(store, "other", 99); err != nil {
		t.Fatalf("99 more rooms beside alpha = %v, want #refused released", err)
	}
}
