package irc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
)

// connectedManagedClient returns a client marked connected over a real
// managedSession that never dials but counts as registered, so a send lands
// in the session's queue.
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
	return client, markLive(t, client)
}

// markLive marks client connected and its never-dialed managedSession
// registered, the state a completed registration leaves both in.
func markLive(t *testing.T, client *Client) *managedSession {
	t.Helper()
	session, ok := client.currentClient().(*managedSession)
	if !ok {
		t.Fatalf("session is %T, want *managedSession", client.currentClient())
	}
	client.connected.Store(true)
	session.registered = true
	return session
}

// TestSendRefusesWhenSessionEndsAfterConnectedCheck is the T-187 TOCTOU
// regression: Send checked the client's connected flag, then queued on a
// session that had ended in between, and returned nil for a line that would
// never be written.
func TestSendRefusesWhenSessionEndsAfterConnectedCheck(t *testing.T) {
	tests := []struct {
		name string
		end  func(*managedSession)
	}{
		{name: "not registered", end: func(s *managedSession) { s.registered = false }},
		{name: "failed", end: func(s *managedSession) { s.fail(errors.New("write: broken pipe")) }},
		{name: "disconnected", end: func(s *managedSession) { _ = s.Disconnect() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, session := connectedManagedClient(t)
			tt.end(session)

			for _, message := range []twitch.OutboundMessage{
				{Channel: "example", Text: "say"},
				{Channel: "example", Text: "reply", ReplyToMessageID: "parent-1"},
			} {
				if err := client.Send(context.Background(), message); !errors.Is(err, twitch.ErrNotConnected) {
					t.Fatalf("Send %q = %v, want ErrNotConnected", message.Text, err)
				}
			}
			if queued := len(session.outgoing); queued != 0 {
				t.Fatalf("ended session queued %d lines, want 0", queued)
			}
		})
	}
}

// TestManagedSessionRefusesSayAfterConnectionEnds covers a session whose
// read loop returned (here on EOF) while the client still thought it live.
func TestManagedSessionRefusesSayAfterConnectionEnds(t *testing.T) {
	session, server := managedPipe(t, nil)
	registered := make(chan struct{})
	session.onConnect = func() { close(registered) }
	result := make(chan error, 1)
	go func() { result <- session.ConnectContext(context.Background()) }()
	initialSetup(t, server)
	if _, err := server.Write([]byte(":tmi.twitch.tv 001 viewer :Welcome\r\n")); err != nil {
		t.Fatalf("write 001: %v", err)
	}
	<-registered
	if err := server.Close(); err != nil {
		t.Fatalf("close server: %v", err)
	}
	sessionResult(t, result)
	if session.terminal != nil || session.closed {
		t.Fatalf("session ended with terminal=%v closed=%v; want a plain EOF", session.terminal, session.closed)
	}

	if err := session.Say("example", "hi"); !errors.Is(err, twitch.ErrNotConnected) {
		t.Fatalf("Say after the connection ended = %v, want ErrNotConnected", err)
	}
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

// TestSendRetryAfterDeniedPermitIsNotADuplicate is the NET-004 regression:
// the duplicate guard recorded the text before the cross-process permit, so a
// retry of a send that never went out was refused as a duplicate.
func TestSendRetryAfterDeniedPermitIsNotADuplicate(t *testing.T) {
	denied := false
	client, err := NewClient(Config{
		ReservePermit: func(context.Context, string, string) error {
			if !denied {
				denied = true
				return sendquota.ErrLimited
			}
			return nil
		},
		Username:   "viewer",
		OAuthToken: "oauth:token",
		Channels:   []string{"example"},
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	markLive(t, client)
	message := twitch.OutboundMessage{Channel: "example", Text: "hi"}

	if err := client.Send(context.Background(), message); !errors.Is(err, twitch.ErrRateLimited) {
		t.Fatalf("first Send = %v, want ErrRateLimited", err)
	}
	if err := client.Send(context.Background(), message); err != nil {
		t.Fatalf("retry after a denied permit = %v, want nil", err)
	}
}

// TestSendRetryAfterFullQueueIsNotADuplicate covers the other failed send: a
// line refused by a full queue was never sent, so its retry is not a repeat.
func TestSendRetryAfterFullQueueIsNotADuplicate(t *testing.T) {
	client, session := connectedManagedClient(t)
	for range cap(session.outgoing) {
		session.outgoing <- "PRIVMSG #example :backlog"
	}
	message := twitch.OutboundMessage{Channel: "example", Text: "hi"}

	if err := client.Send(context.Background(), message); !errors.Is(err, twitch.ErrSendQueueFull) {
		t.Fatalf("Send on a full queue = %v, want ErrSendQueueFull", err)
	}
	<-session.outgoing
	if err := client.Send(context.Background(), message); err != nil {
		t.Fatalf("retry after the queue drained = %v, want nil", err)
	}
}

// TestSendRejectsRepeatOfAQueuedMessage keeps Twitch's duplicate rule: once a
// line is queued, the same text to the same destination is refused, while a
// reply to a message has its own key.
func TestSendRejectsRepeatOfAQueuedMessage(t *testing.T) {
	client, _ := connectedManagedClient(t)
	message := twitch.OutboundMessage{Channel: "example", Text: "gg"}

	if err := client.Send(context.Background(), message); err != nil {
		t.Fatalf("first Send = %v, want nil", err)
	}
	if err := client.Send(context.Background(), message); !errors.Is(err, twitch.ErrDuplicateMessage) {
		t.Fatalf("repeat Send = %v, want ErrDuplicateMessage", err)
	}
	reply := twitch.OutboundMessage{Channel: "example", Text: "gg", ReplyToMessageID: "parent-1"}
	if err := client.Send(context.Background(), reply); err != nil {
		t.Fatalf("same text as a reply = %v, want nil", err)
	}
}

// TestSendTakesPermitsFromConfiguredQuota pins the Config.Quota seam
// (ARCH-018): the send permit comes from the injected Store, on its clock,
// not from twi's state directory.
func TestSendTakesPermitsFromConfiguredQuota(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	client, err := NewClient(Config{
		Quota:      sendquota.NewStore(root, func() time.Time { return now }),
		Username:   "viewer",
		OAuthToken: "oauth:token",
		Channels:   []string{"example"},
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	markLive(t, client)

	if err := client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: "first"}); err != nil {
		t.Fatalf("first Send = %v, want nil", err)
	}
	if err := client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: "second"}); !errors.Is(err, twitch.ErrRateLimited) {
		t.Fatalf("second Send at the same instant = %v, want ErrRateLimited", err)
	}
	if _, err := os.Stat(filepath.Join(root, "send-quota")); err != nil {
		t.Fatalf("permit journal not under the configured root: %v", err)
	}
}

// TestRateLimitedSendNamesTheBindingLimit is the NET-027 regression: a send
// refused by the one-second per-channel pace was reported as the 20 messages
// per 30 seconds account limit. The refusal still matches ErrRateLimited.
func TestRateLimitedSendNamesTheBindingLimit(t *testing.T) {
	now := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	for _, tc := range []struct {
		name    string
		earlier int // permits the account already used on other channels
		want    string
	}{
		{"channel pace", 0, "sending too fast for the per-channel pace; retry in 1s"},
		{"account window", 19, "sending too fast for the account 30-second window; retry in 30s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			quota := sendquota.NewStore(t.TempDir(), clock)
			for i := range tc.earlier {
				permit := sendquota.Permit{Account: "viewer", Channel: fmt.Sprintf("other%d", i), Role: sendquota.RoleNormal, Policy: sendquota.FailFast}
				if err := quota.AcquireForRole(context.Background(), permit); err != nil {
					t.Fatal(err)
				}
			}
			client, err := NewClient(Config{Quota: quota, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}})
			if err != nil {
				t.Fatalf("NewClient returned error: %v", err)
			}
			markLive(t, client)
			if err := client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: "first"}); err != nil {
				t.Fatalf("first Send = %v, want nil", err)
			}

			err = client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: "second"})

			if !errors.Is(err, twitch.ErrRateLimited) {
				t.Fatalf("second Send = %v, want ErrRateLimited", err)
			}
			if err.Error() != tc.want {
				t.Fatalf("second Send text = %q, want %q", err.Error(), tc.want)
			}
		})
	}
}
