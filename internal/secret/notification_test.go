package secret

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/textsafe"
)

func TestSanitizeNotificationTextStripsHostileAndRedacts(t *testing.T) {
	t.Parallel()
	oauthTok := "oa\x1buth:" + "secret-token-123"
	queryTok := "access_\u202etoken=secret-val\u202c"
	hostile := "9;4;3;50\x00\x07\x1b]9;evil\x07\x1b[31m\x9b\x9d\x9c\u061c\u202e\u2066\u2028\u2029  " + oauthTok + "  " + queryTok

	got := SanitizeNotificationText(hostile, NotificationBodyCells, nil)
	if !utf8.ValidString(got) {
		t.Fatalf("SanitizeNotificationText returned invalid UTF-8: %q", got)
	}
	if textsafe.NeedsSanitizing(got) {
		t.Fatalf("SanitizeNotificationText still needs sanitizing: %q", got)
	}
	for _, bad := range []string{"\x00", "\x07", "\x1b", "\x9b", "\x9d", "\x9c", "\u061c", "\u202e", "\u202c", "\u2066", "\u2028", "\u2029", "secret-token-123", "secret-val", "  "} {
		if strings.Contains(got, bad) {
			t.Errorf("SanitizeNotificationText(%q) = %q, contains forbidden %q", hostile, got, bad)
		}
	}
	if strings.Count(got, RedactedSecret) < 2 {
		t.Errorf("SanitizeNotificationText(%q) = %q, want both secrets redacted", hostile, got)
	}
}

func TestTerminalNotificationPayloadMatchesSanitizeAndPrefixesTwi(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, title, body string
	}{
		{"normal", "Raid in #example", "15 raiders"},
		{"osc9 digit prefix", "9;4;3;50", "9;2;inject oauth:fake-secret"},
		{"escape and bidi smuggling", "\x1b]9;0;pwn\x07\u202eRaid\u202c", "Bearer fake-bearer-99\r\n\x9b2J"},
		{"empty title with osc9 body", "\x1b\u202e\x07", "9;4;3;50 access_token=fake-secret-42"},
		{"both empty", "", "   \x1b\u202e  "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deskTitle, deskBody := SanitizeNotification(tt.title, tt.body, nil)
			termTitle, termBody := TerminalNotificationPayload(tt.title, tt.body, nil)
			if !strings.HasPrefix(termTitle, TerminalNotificationPrefix) {
				t.Fatalf("termTitle = %q, want prefix %q", termTitle, TerminalNotificationPrefix)
			}
			if textsafe.NeedsSanitizing(termTitle) || textsafe.NeedsSanitizing(termBody) {
				t.Fatalf("terminal payload still needs sanitizing: title=%q body=%q", termTitle, termBody)
			}
			switch {
			case deskTitle != "":
				if got := strings.TrimPrefix(termTitle, TerminalNotificationPrefix); got != deskTitle || termBody != deskBody {
					t.Errorf("terminal = (%q, %q), want desktop (%q, %q)", got, termBody, deskTitle, deskBody)
				}
			case deskBody != "":
				if got := strings.TrimPrefix(termTitle, TerminalNotificationPrefix); got != deskBody || termBody != "" {
					t.Errorf("empty-title terminal = (%q, %q), want (%q, \"\")", got, termBody, deskBody)
				}
			}
		})
	}
}
