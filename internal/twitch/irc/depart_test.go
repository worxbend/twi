package irc

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

// fillOutgoing leaves no room in the session's outbound queue.
func fillOutgoing(session *managedSession) {
	for range cap(session.outgoing) {
		session.outgoing <- "PRIVMSG #example :backlog"
	}
}

// TestManagedSessionDepartOnFullQueueKeepsSessionAndChannel is the T-187
// regression: a PART that did not fit the outbound queue closed the session,
// dropping every joined channel to leave one.
func TestManagedSessionDepartOnFullQueueKeepsSessionAndChannel(t *testing.T) {
	session := newManagedSession("viewer", "oauth:token", []string{"alpha", "beta"})
	session.registered = true
	fillOutgoing(session)

	err := session.Depart("alpha")

	if !errors.Is(err, twitch.ErrSendQueueFull) {
		t.Fatalf("Depart on a full queue = %v, want ErrSendQueueFull", err)
	}
	if session.terminal != nil {
		t.Fatalf("full queue during PART closed the session: %v", session.terminal)
	}
	if !slices.Equal(session.channels, []string{"alpha", "beta"}) {
		t.Fatalf("channels = %v, want alpha kept: the PART never went out", session.channels)
	}
}

// TestClientDepartOnFullQueueReturnsErrorAndKeepsChannel checks the caller's
// side: the error reaches it, and the channel stays on the reconnect list
// because the server still has it joined.
func TestClientDepartOnFullQueueReturnsErrorAndKeepsChannel(t *testing.T) {
	client, session := connectedManagedClient(t)
	session.registered = true
	fillOutgoing(session)

	err := client.Depart(context.Background(), "example")

	if !errors.Is(err, twitch.ErrSendQueueFull) {
		t.Fatalf("Depart on a full queue = %v, want ErrSendQueueFull", err)
	}
	if session.terminal != nil {
		t.Fatalf("full queue during PART closed the session: %v", session.terminal)
	}
	if !slices.Equal(client.channels, []string{"example"}) {
		t.Fatalf("client channels = %v, want example kept for retry", client.channels)
	}
}

// TestClientDepartQueuesPartOnRegisteredSession keeps the happy path: the
// PART is queued and the channel leaves both lists.
func TestClientDepartQueuesPartOnRegisteredSession(t *testing.T) {
	client, session := connectedManagedClient(t)
	session.registered = true

	if err := client.Depart(context.Background(), "example"); err != nil {
		t.Fatalf("Depart = %v, want nil", err)
	}
	if line := <-session.outgoing; line != "PART #example" {
		t.Fatalf("queued %q, want PART #example", line)
	}
	if len(client.channels) != 0 || len(session.channels) != 0 {
		t.Fatalf("channels client=%v session=%v, want both empty", client.channels, session.channels)
	}
}
