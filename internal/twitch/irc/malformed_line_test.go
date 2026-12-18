package irc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	gempir "github.com/gempir/go-twitch-irc/v4"

	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// malformedProbeLines are lines gempir v4.4.1 panics on (SEC-2): a badge
// without a version, an emote range past the end of empty text or reversed,
// and commands whose parser indexes a first parameter the line lacks.
var malformedProbeLines = []string{
	"@badges=foo :a!a@a.tmi.twitch.tv PRIVMSG #c :hi",
	"@emotes=25:0-4 :a!a@a.tmi.twitch.tv PRIVMSG #c :",
	"@emotes=25:5-2 :a!a@a.tmi.twitch.tv PRIVMSG #c :Kappa",
	"@badges=foo :tmi.twitch.tv USERNOTICE #c :hi",
	"@badges=foo :tmi.twitch.tv USERSTATE #c",
	"@badges=foo :tmi.twitch.tv GLOBALUSERSTATE",
	"@badges=foo :a!a@a WHISPER b :hi",
	":tmi.twitch.tv PRIVMSG",
	"PRIVMSG",
	"@ PRIVMSG",
	":tmi.twitch.tv CLEARCHAT",
	":tmi.twitch.tv NOTICE",
	":tmi.twitch.tv ROOMSTATE",
	":tmi.twitch.tv USERNOTICE",
	":tmi.twitch.tv CLEARMSG",
}

func TestParseWireLineContainsParserPanics(t *testing.T) {
	t.Parallel()
	for _, line := range malformedProbeLines {
		if message, err := parseWireLine(line); !errors.Is(err, errMalformedLine) || message != nil {
			t.Errorf("parseWireLine(%q) = %T, %v; want nil, errMalformedLine", line, message, err)
		}
	}
	// The probe's lines that gempir parses keep parsing.
	for line, want := range map[string]string{
		"@badge-info=foo :a!a@a.tmi.twitch.tv PRIVMSG #c :hi":             "*twitch.PrivateMessage",
		"@emotes=25:-5-2 :a!a@a.tmi.twitch.tv PRIVMSG #c :Kappa":          "*twitch.PrivateMessage",
		"@tmi-sent-ts=abc :a!a@a.tmi.twitch.tv PRIVMSG #c :Kappa":         "*twitch.PrivateMessage",
		"@msg-param-cumulative-months=x :tmi.twitch.tv USERNOTICE #c :hi": "*twitch.UserNoticeMessage",
		":tmi.twitch.tv 353":                                                   "*twitch.NamesMessage",
		":tmi.twitch.tv JOIN":                                                  "*twitch.UserJoinMessage",
		"@emote-sets=0 :tmi.twitch.tv GLOBALUSERSTATE":                         "*twitch.GlobalUserStateMessage",
		"@room-id=1;slow=0 :tmi.twitch.tv ROOMSTATE #alpha":                    "*twitch.RoomStateMessage",
		"@msg-id=slow_on :tmi.twitch.tv NOTICE #alpha :Slow mode enabled":      "*twitch.NoticeMessage",
		"@target-msg-id=message-id :tmi.twitch.tv CLEARMSG #alpha :hello":      "*twitch.ClearMessage",
		"@room-id=1;target-user-id=2 :tmi.twitch.tv CLEARCHAT #alpha :person":  "*twitch.ClearChatMessage",
		"@id=message-id;user-id=2 :person!p@p.tmi.twitch.tv PRIVMSG #alpha :x": "*twitch.PrivateMessage",
	} {
		if message, err := parseWireLine(line); err != nil || fmt.Sprintf("%T", message) != want {
			t.Errorf("parseWireLine(%q) = %T, %v; want %s", line, message, err, want)
		}
	}
}

func TestNewMalformedLineKeepsAShortDisplaySafePrefix(t *testing.T) {
	t.Parallel()
	line := "\x1b[2J\u202e" + strings.Repeat("x", 64)
	got := newMalformedLine(line).prefix
	if want := textsafe.Display(line[:32]); got != want {
		t.Fatalf("prefix = %q, want %q", got, want)
	}
	if got := newMalformedLine("PRIVMSG").prefix; got != "PRIVMSG" {
		t.Fatalf("short line prefix = %q, want the whole line", got)
	}
}

// TestManagedSessionKeepsReadingAfterMalformedLines feeds every probe line
// through the real read loop: each is forwarded as a *malformedLine, and the
// valid line after them still arrives.
func TestManagedSessionKeepsReadingAfterMalformedLines(t *testing.T) {
	session, server := managedPipe(t, nil)
	seen := make(chan gempir.Message, len(malformedProbeLines)+1)
	session.onMessage = func(message gempir.Message) { seen <- message }
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- session.ConnectContext(ctx) }()
	initialSetup(t, server)
	for _, line := range malformedProbeLines {
		fmt.Fprint(server, line+"\r\n")
	}
	fmt.Fprint(server, "@id=message-id;user-id=2;room-id=1 :person!person@person.tmi.twitch.tv PRIVMSG #alpha :hello\r\n")
	for i := range malformedProbeLines {
		if got := <-seen; fmt.Sprintf("%T", got) != "*irc.malformedLine" {
			t.Fatalf("message %d = %T, want *irc.malformedLine", i, got)
		}
	}
	if got := dispatchedName(t, <-seen); got != "private" {
		t.Fatalf("message after the malformed lines = %s, want private", got)
	}
	cancel()
	if err := sessionResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("session result = %v, want context.Canceled", err)
	}
}

// TestClientCountsAndLogsMalformedLines runs the probe lines through a
// Client on a real session: no line ends the session or reaches the event
// stream, MalformedLines counts each, the debug log names each with a short
// prefix, and the chat message after them is delivered.
func TestClientCountsAndLogsMalformedLines(t *testing.T) {
	t.Parallel()
	conn, server := net.Pipe()
	t.Cleanup(func() { conn.Close(); server.Close() })
	go serveMalformedLines(server)
	factory := func(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message)) chatSession {
		session := newManagedSession(username, token, channels, onConnect, onMessage)
		session.dial = func(context.Context) (net.Conn, error) { return conn, nil }
		session.reserve = func(context.Context, sendquota.ConnectionKind, int) error { return nil }
		return session
	}
	var logs bytes.Buffer
	client, err := NewClient(Config{Username: "viewer", OAuthToken: "oauth:test-token", Channels: []string{"alpha"},
		DebugLogger: debuglog.New(&logs, debuglog.Options{Enabled: true}), sessionFactory: factory, reserveChannels: tempChannelLeases(t)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	events, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for event := range events {
		if event.Kind == twitch.EventMessage {
			if event.Message.Text != "hello" {
				t.Fatalf("message = %q, want the line after the malformed ones", event.Message.Text)
			}
			break
		}
		if event.Kind == twitch.EventRaw || event.Kind == twitch.EventNotice || event.Kind == twitch.EventUserNotice {
			t.Fatalf("a malformed line reached the event stream: %+v", event)
		}
	}
	if got := client.MalformedLines(); got != uint64(len(malformedProbeLines)) {
		t.Fatalf("MalformedLines() = %d, want %d", got, len(malformedProbeLines))
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	prefixes := malformedLinePrefixes(t, logs.String())
	if len(prefixes) != len(malformedProbeLines) {
		t.Fatalf("logged %d malformed lines, want %d: %v", len(prefixes), len(malformedProbeLines), prefixes)
	}
	for i, prefix := range prefixes {
		if want := newMalformedLine(malformedProbeLines[i]).prefix; prefix != want {
			t.Errorf("logged prefix %d = %q, want %q", i, prefix, want)
		}
	}
}

// serveMalformedLines plays Twitch on server: it welcomes the client, then
// sends every probe line and one chat message after them.
func serveMalformedLines(server net.Conn) {
	reader := bufio.NewReader(server)
	for range 3 {
		if _, err := reader.ReadString('\n'); err != nil {
			return
		}
	}
	fmt.Fprint(server, ":tmi.twitch.tv 001 viewer :Welcome\r\n")
	_, _ = reader.ReadString('\n') // JOIN #alpha
	for _, line := range malformedProbeLines {
		fmt.Fprint(server, line+"\r\n")
	}
	fmt.Fprint(server, "@id=m1;user-id=2;room-id=1 :person!person@person.tmi.twitch.tv PRIVMSG #alpha :hello\r\n")
	_, _ = reader.ReadString('\n')
}

// malformedLinePrefixes returns the prefix of every twitch.irc.malformed_line
// record in logs, in order.
func malformedLinePrefixes(t *testing.T, logs string) []string {
	t.Helper()
	var prefixes []string
	for line := range strings.Lines(logs) {
		var record struct{ Event, Prefix string }
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("debug record %q: %v", line, err)
		}
		if record.Event == "twitch.irc.malformed_line" {
			prefixes = append(prefixes, record.Prefix)
		}
	}
	return prefixes
}
