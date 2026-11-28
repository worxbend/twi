package irc

import (
	"context"
	"errors"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

// connectedManagedClient returns a client marked connected over a real
// managedSession that never dials, so a send lands in the session's queue.
func connectedManagedClient(t *testing.T) (*Client, *managedSession) {
	t.Helper()
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:token",
		Channels:   []string{"example"},
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	client.connected.Store(true)
	session, ok := client.currentClient().(*managedSession)
	if !ok {
		t.Fatalf("session is %T, want *managedSession", client.currentClient())
	}
	return client, session
}

// TestSendRejectsInvalidReplyIDWithoutClosingSession is the NET-003
// regression: Send returned nil for a reply id the session then refused, and
// the refusal closed the session and every joined channel with it.
func TestSendRejectsInvalidReplyIDWithoutClosingSession(t *testing.T) {
	client, session := connectedManagedClient(t)

	err := client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: "x", ReplyToMessageID: "a b"})
	if err == nil {
		t.Fatal("Send with reply id \"a b\" returned nil, want an error")
	}
	if session.terminal != nil {
		t.Fatalf("invalid reply id closed the session: %v", session.terminal)
	}
	if queued := len(session.outgoing); queued != 0 {
		t.Fatalf("invalid reply queued %d lines, want 0", queued)
	}
	if err := client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: "still here"}); err != nil {
		t.Fatalf("Send after a rejected reply returned %v, want nil", err)
	}
}

// TestSendReportsFullQueueWithoutClosingSession covers the other NET-003
// trigger: a full outbound queue refuses the line with ErrSendQueueFull and
// leaves the session up, instead of returning nil and closing it.
func TestSendReportsFullQueueWithoutClosingSession(t *testing.T) {
	client, session := connectedManagedClient(t)
	for range cap(session.outgoing) {
		session.outgoing <- "PRIVMSG #example :backlog"
	}

	for _, message := range []twitch.OutboundMessage{
		{Channel: "example", Text: "say"},
		{Channel: "example", Text: "reply", ReplyToMessageID: "parent-1"},
	} {
		if err := client.Send(context.Background(), message); !errors.Is(err, twitch.ErrSendQueueFull) {
			t.Fatalf("Send %q on a full queue = %v, want ErrSendQueueFull", message.Text, err)
		}
	}
	if session.terminal != nil {
		t.Fatalf("full queue closed the session: %v", session.terminal)
	}
}
