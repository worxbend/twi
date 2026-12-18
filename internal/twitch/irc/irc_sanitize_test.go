package irc

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/worxbend/twi/internal/twitch"
)

func TestSanitizeIRCTextNeutralizesCommandInjection(t *testing.T) {
	// IRC frames messages with CRLF. Without sanitizing, everything after the
	// newline is parsed as a fresh command from the authenticated user.
	tests := []struct {
		name string
		text string
	}{
		{"crlf", "hello\r\nPART #victim"},
		{"lf", "hello\nPRIVMSG #other :spam"},
		{"cr", "hello\rQUIT"},
		{"leading", "\r\nJOIN #attacker"},
		{"repeated", "a\r\nb\r\nc"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeText(tc.text)
			if strings.ContainsAny(got, "\r\n") {
				t.Fatalf("sanitizeText(%q) = %q, still contains a line break", tc.text, got)
			}
		})
	}
}

func TestSanitizeIRCTextKeepsVisibleContent(t *testing.T) {
	got := sanitizeText("hello\r\nworld")
	if want := "hello  world"; got != want {
		t.Fatalf("sanitizeText = %q, want %q", got, want)
	}
}

func TestSanitizeIRCTextDropsAllControls(t *testing.T) {
	got := sanitizeText("\x01ACTION wa\x07ves\x1b[31m\x01")
	if want := "ACTION waves[31m"; got != want {
		t.Fatalf("sanitizeText = %q, want %q", got, want)
	}
}

// TestSanitizeIRCTextDropsPastedCTCPDelimiter guards the wire boundary: the
// CTCP delimiter is framing Send adds for /me after sanitizing, so in user
// text it must be dropped like any other control -- a pasted "\x01VERSION\x01"
// would otherwise reach the channel as a raw CTCP command.
func TestSanitizeIRCTextDropsPastedCTCPDelimiter(t *testing.T) {
	got := sanitizeText("\x01VERSION\x01")
	if want := "VERSION"; got != want {
		t.Fatalf("sanitizeText = %q, want %q", got, want)
	}
}

func TestSanitizeIRCTextPreservesUnicode(t *testing.T) {
	const text = "こんにちは 👋 café"
	if got := sanitizeText(text); got != text {
		t.Fatalf("sanitizeText(%q) = %q, want it unchanged", text, got)
	}
}

func TestSanitizeIRCTextTruncatesToTwitchLimit(t *testing.T) {
	got := sanitizeText(strings.Repeat("か", 600))
	if runes := []rune(got); len(runes) != twitch.MaxChatMessageRunes {
		t.Fatalf("len(runes) = %d, want %d", len(runes), twitch.MaxChatMessageRunes)
	}
}

func TestSanitizeIRCTextLeavesShortMessagesAlone(t *testing.T) {
	const text = "gg wp that was a great play"
	if got := sanitizeText(text); got != text {
		t.Fatalf("sanitizeText(%q) = %q, want it unchanged", text, got)
	}
}

// TestStripControlCharsNeutralizesCommandInjection guards the wire values
// (username, OAuth token, channel name) that reach gempir's raw PASS/NICK/JOIN
// writes: unlike chat text, an embedded CRLF there would let an attacker who
// controls one of these fields smuggle a second IRC command past our own
// framing, not just the user's own message.
func TestStripControlCharsNeutralizesCommandInjection(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"crlf", "user\r\nPART #victim"},
		{"lf", "user\nQUIT"},
		{"cr", "user\rNICK evil"},
		{"tab", "user\tname"},
		{"del", "user\x7fname"},
		{"c1 nel", "user\u0085name"},
		{"c1 csi", "user\u009b[31mname"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := stripControlChars(tc.in)
			for _, r := range got {
				if unicode.IsControl(r) {
					t.Fatalf("stripControlChars(%q) = %q, still contains control rune %U", tc.in, got, r)
				}
			}
		})
	}
}

func TestStripControlCharsPreservesUnicode(t *testing.T) {
	const text = "naïve_こんにちは_user"
	if got := stripControlChars(text); got != text {
		t.Fatalf("stripControlChars(%q) = %q, want it unchanged", text, got)
	}
}

// TestNormalizeChannelStripsEmbeddedControlChars is a regression test for the
// same CRLF-smuggling class TestStripControlCharsNeutralizesCommandInjection
// covers, through the actual entry point channel names take before they
// reach the wire.
func TestNormalizeChannelStripsEmbeddedControlChars(t *testing.T) {
	got := normalizeChannel("foo\r\nJOIN #attacker")
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("normalizeChannel with embedded CRLF = %q, still contains a line break", got)
	}
}

// TestNewClientStripsControlCharsFromCredentials verifies C0/C1 controls are
// stripped from valid single-token credentials without leaving line breaks.
func TestNewClientStripsControlCharsFromCredentials(t *testing.T) {
	t.Parallel()
	client, err := NewClient(Config{
		Username:   "user\r\n\u0085QUIT",
		Channels:   []string{"demo\u009b"},
		OAuthToken: "oauth:abc\r\n\u0085def",
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	if client.username != "userQUIT" || client.token != "oauth:abcdef" || len(client.channels) != 1 || client.channels[0] != "demo" {
		t.Fatalf("got username=%q token=%q channels=%v", client.username, client.token, client.channels)
	}
}

func TestNewClientRejectsWireParameterSmuggling(t *testing.T) {
	t.Parallel()
	badValues := []string{"a b", "a\tb", "a,b", "a:b", "a\u00a0b"}
	for _, bad := range badValues {
		if _, err := NewClient(Config{Username: bad, OAuthToken: "oauth:valid", Channels: []string{"demo"}}); err == nil {
			t.Errorf("NewClient accepted username %q", bad)
		}
		if _, err := NewClient(Config{Username: "viewer", OAuthToken: "oauth:" + bad, Channels: []string{"demo"}}); err == nil {
			t.Errorf("NewClient accepted token %q", "oauth:"+bad)
		}
		if _, err := NewClient(Config{Username: "viewer", OAuthToken: "oauth:valid", Channels: []string{bad}}); err == nil {
			t.Errorf("NewClient accepted channel %q", bad)
		}
	}
	for _, badToken := range []string{":oauth:abc", "oauth:", "oauth:abc\r\nPRIVMSG #victim :spam"} {
		if _, err := NewClient(Config{Username: "viewer", OAuthToken: badToken, Channels: []string{"demo"}}); err == nil {
			t.Errorf("NewClient accepted malformed token %q", badToken)
		}
	}
}

func TestClientAndSessionRejectChannelSmuggling(t *testing.T) {
	t.Parallel()
	client, session := connectedManagedClient(t)
	badChannels := []string{"alpha beta", "alpha\tbeta", "alpha,beta", "alpha:beta", "alpha\u00a0beta", "# alpha"}
	for _, bad := range badChannels {
		if err := client.Join(context.Background(), bad); err == nil {
			t.Errorf("Client.Join accepted %q", bad)
		}
		if err := client.Part(context.Background(), bad); err == nil {
			t.Errorf("Client.Part accepted %q", bad)
		}
		if err := client.Send(context.Background(), twitch.OutboundMessage{Channel: bad, Text: "hi"}); err == nil {
			t.Errorf("Client.Send accepted %q", bad)
		}
		if err := session.Say(bad, "hi"); err == nil {
			t.Errorf("managedSession.Say accepted %q", bad)
		}
		if err := session.Reply(bad, "parent-1", "hi"); err == nil {
			t.Errorf("managedSession.Reply accepted %q", bad)
		}
		if err := session.Part(bad); err == nil {
			t.Errorf("managedSession.Part accepted %q", bad)
		}
		session.Join(bad)
	}
	if len(session.outgoing) != 0 || len(session.joins) != 0 {
		t.Fatalf("invalid channels queued wire traffic: outgoing=%d joins=%d", len(session.outgoing), len(session.joins))
	}
}

func TestTruncateChatMessagePreservesGraphemeClusters(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		input     string
		want      string
		wantRunes int
	}{
		{
			name:      "ZWJ family emoji at 500-rune boundary",
			input:     strings.Repeat("x", twitch.MaxChatMessageRunes-2) + "👨‍👩‍👧‍👦" + "tail",
			want:      strings.Repeat("x", twitch.MaxChatMessageRunes-2),
			wantRunes: twitch.MaxChatMessageRunes - 2,
		},
		{
			name:      "flag emoji at 500-rune boundary",
			input:     strings.Repeat("x", twitch.MaxChatMessageRunes-1) + "🇺🇸",
			want:      strings.Repeat("x", twitch.MaxChatMessageRunes-1),
			wantRunes: twitch.MaxChatMessageRunes - 1,
		},
		{
			name:      "combining acute accent at 500-rune boundary",
			input:     strings.Repeat("x", twitch.MaxChatMessageRunes-1) + "e\u0301",
			want:      strings.Repeat("x", twitch.MaxChatMessageRunes-1),
			wantRunes: twitch.MaxChatMessageRunes - 1,
		},
		{
			// क्ष is one cluster of three runes (GB9c); cutting after क्
			// would leave a dangling virama.
			name:      "Devanagari conjunct at 500-rune boundary",
			input:     strings.Repeat("a", twitch.MaxChatMessageRunes-2) + "\u0915\u094d\u0937",
			want:      strings.Repeat("a", twitch.MaxChatMessageRunes-2),
			wantRunes: twitch.MaxChatMessageRunes - 2,
		},
		{
			name:      "action with ZWJ emoji keeps closing CTCP delimiter",
			input:     "\x01ACTION " + strings.Repeat("x", twitch.MaxChatMessageRunes-11) + "👨‍👩‍👧‍👦" + "\x01",
			want:      "\x01ACTION " + strings.Repeat("x", twitch.MaxChatMessageRunes-11) + "\x01",
			wantRunes: twitch.MaxChatMessageRunes - 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := truncateChatMessage(tc.input)
			if got != tc.want {
				t.Fatalf("truncateChatMessage = %q, want %q", got, tc.want)
			}
			if gotRunes := len([]rune(got)); gotRunes != tc.wantRunes {
				t.Fatalf("len(runes) = %d, want %d", gotRunes, tc.wantRunes)
			}
		})
	}
}
