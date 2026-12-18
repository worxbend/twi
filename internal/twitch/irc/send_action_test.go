package irc

import (
	"context"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

// TestSendFramesAnActionAsCTCP pins where the "/me" wire format is produced.
//
// It used to be built in internal/app, which meant the Bubble Tea package was
// constructing IRC wire format and this package's truncation had to detect the
// delimiter afterwards so it would not cut the closing one off. The transport
// now owns both ends of that.
func TestSendFramesAnActionAsCTCP(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil }, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}, sessionFactory: fixedSession(session)})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	client.connected.Store(true)

	if err := client.Send(context.Background(), twitch.OutboundMessage{
		Channel: "example", Text: "waves at chat", Action: true,
	}); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}
	if err := client.Send(context.Background(), twitch.OutboundMessage{
		Channel: "example", Text: "plain message",
	}); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}

	said := session.saidLines()
	if len(said) != 2 {
		t.Fatalf("said %d lines, want 2", len(said))
	}
	if got, want := said[0], "example\x00\x01ACTION waves at chat\x01"; got != want {
		t.Errorf("action line = %q, want %q", got, want)
	}
	if got, want := said[1], "example\x00plain message"; got != want {
		t.Errorf("ordinary line = %q, want %q: only an action is framed", got, want)
	}
}

// TestSendDropsPastedCTCPFromPlainMessage guards the wire boundary the other
// way from TestSendFramesAnActionAsCTCP: the CTCP delimiter is framing Send
// adds for /me after sanitizing, so in user-typed text it is a control
// character like any other. A pasted "\x01VERSION\x01" must not reach the
// channel as a raw CTCP command.
func TestSendDropsPastedCTCPFromPlainMessage(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil }, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}, sessionFactory: fixedSession(session)})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	client.connected.Store(true)

	if err := client.Send(context.Background(), twitch.OutboundMessage{
		Channel: "example", Text: "\x01VERSION\x01",
	}); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}

	said := session.saidLines()
	if len(said) != 1 {
		t.Fatalf("said %d lines, want 1", len(said))
	}
	if got, want := said[0], "example\x00VERSION"; got != want {
		t.Errorf("line = %q, want %q: a pasted CTCP delimiter must be dropped", got, want)
	}
}

// TestSendTruncatesActionKeepingClosingDelimiter guards the /me framing under
// truncation: dropping the closing CTCP delimiter makes every client render
// the raw wrapper as text.
func TestSendTruncatesActionKeepingClosingDelimiter(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil }, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}, sessionFactory: fixedSession(session)})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	client.connected.Store(true)

	if err := client.Send(context.Background(), twitch.OutboundMessage{
		Channel: "example", Text: strings.Repeat("x", 600), Action: true,
	}); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}

	said := session.saidLines()
	if len(said) != 1 {
		t.Fatalf("said %d lines, want 1", len(said))
	}
	runes := []rune(strings.TrimPrefix(said[0], "example\x00"))
	if len(runes) != twitch.MaxChatMessageRunes {
		t.Fatalf("action line = %d runes, want %d", len(runes), twitch.MaxChatMessageRunes)
	}
	if runes[0] != ctcpDelimiter || runes[len(runes)-1] != ctcpDelimiter {
		t.Fatalf("truncated action lost its CTCP wrapper: %q ... %q",
			string(runes[0]), string(runes[len(runes)-1]))
	}
}

// TestSendTruncatesActionOnClusterBoundary covers a TUI "/me": the composer
// caps the typed text at 500 runes, but the CTCP wrapper Send adds can push
// the wire text past the limit. The cut must then fall between clusters, not
// inside the conjunct क्ष (three runes, one cluster) that straddles it.
func TestSendTruncatesActionOnClusterBoundary(t *testing.T) {
	t.Parallel()
	session := &fakeIRCSession{}
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil }, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}, sessionFactory: fixedSession(session)})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	client.connected.Store(true)

	// "\x01ACTION " is 8 runes and the closing delimiter 1, so 489 + 3 runes
	// of text make a 501-rune wire line.
	prefix := strings.Repeat("x", twitch.MaxChatMessageRunes-11)
	if err := client.Send(context.Background(), twitch.OutboundMessage{
		Channel: "example", Text: prefix + "\u0915\u094d\u0937", Action: true,
	}); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}

	said := session.saidLines()
	if len(said) != 1 {
		t.Fatalf("said %d lines, want 1", len(said))
	}
	if got, want := said[0], "example\x00\x01ACTION "+prefix+"\x01"; got != want {
		t.Fatalf("action line ends %q, want %q: the conjunct must be dropped whole",
			got[max(0, len(got)-12):], want[len(want)-12:])
	}
}

// TestSendRefusesActionWhoseBodyCannotBeCut covers a TUI "/me" whose text is
// a single grapheme cluster longer than the wire allows: क् repeated (GB9c
// joins the chain) or a base under a run of combining marks. The composer
// accepts 500 runes, the CTCP wrapper pushes the wire text past the limit,
// and the cut drops the cluster whole. Send must refuse the message rather
// than queue an empty "\x01ACTION \x01" and report success. Marks alone also
// absorb the space after ACTION, so the cut leaves "\x01ACTION\x01".
func TestSendRefusesActionWhoseBodyCannotBeCut(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"virama chain":  strings.Repeat("\u0915\u094d", 248),
		"combining run": "a" + strings.Repeat("\u0301", 495),
		"marks only":    strings.Repeat("\u0301", 496),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session := &fakeIRCSession{}
			client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil }, Username: "viewer", OAuthToken: "oauth:token", Channels: []string{"example"}, sessionFactory: fixedSession(session)})
			if err != nil {
				t.Fatalf("NewClient returned error: %v", err)
			}
			client.connected.Store(true)

			err = client.Send(context.Background(), twitch.OutboundMessage{Channel: "example", Text: text, Action: true})
			if err == nil || !strings.Contains(err.Error(), "too long") {
				t.Fatalf("Send error = %v, want a too-long error for an action that cannot be cut on a cluster boundary", err)
			}
			if said := session.saidLines(); len(said) != 0 {
				t.Fatalf("said %q, want nothing sent", said)
			}
		})
	}
}
