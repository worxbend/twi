package irc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

var errDialSentinel = errors.New("dial sentinel")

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
