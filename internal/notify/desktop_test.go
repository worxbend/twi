package notify

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/termtext"
)

func TestDesktopNotificationCommandByPlatform(t *testing.T) {
	name, args, ok := desktopNotificationCommand("linux", "Raid in #example", "15 raiders")
	if !ok || name != "notify-send" {
		t.Fatalf("linux command = %q %#v ok=%v, want notify-send", name, args, ok)
	}
	if got, want := args[len(args)-2], "Raid in #example"; got != want {
		t.Fatalf("linux title arg = %q, want %q", got, want)
	}
	if got, want := args[len(args)-1], "15 raiders"; got != want {
		t.Fatalf("linux body arg = %q, want %q", got, want)
	}

	name, args, ok = desktopNotificationCommand("darwin", "Raid in #example", "15 raiders")
	if !ok || name != "osascript" {
		t.Fatalf("darwin command = %q %#v ok=%v, want osascript", name, args, ok)
	}
	if got, want := args[len(args)-2], "Raid in #example"; got != want {
		t.Fatalf("darwin title arg = %q, want %q", got, want)
	}
	if got, want := args[len(args)-1], "15 raiders"; got != want {
		t.Fatalf("darwin body arg = %q, want %q", got, want)
	}

	name, args, ok = desktopNotificationCommand("windows", "Raid in #example", "15 raiders")
	if !ok || name != "powershell.exe" {
		t.Fatalf("windows command = %q %#v ok=%v, want powershell.exe", name, args, ok)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-EncodedCommand") {
		t.Fatalf("windows args missing encoded command: %#v", args)
	}
	if strings.Contains(joined, "Raid in #example") || strings.Contains(joined, "15 raiders") {
		t.Fatalf("windows args include raw notification text, want encoded command: %#v", args)
	}

	if _, _, ok := desktopNotificationCommand("plan9", "Raid", "body"); ok {
		t.Fatal("unsupported platform returned ok=true")
	}
}

func TestWindowsToastCommandEscapesPowerShellInterpolation(t *testing.T) {
	script := decodeWindowsToastScript(t, windowsToastPowerShellCommand(
		"$(whoami) $env:USERNAME",
		"run `$(calc.exe) back`tick",
	))
	start := strings.Index(script, "@\"")
	end := strings.Index(script, "\"@")
	if start < 0 || end < 0 || end <= start {
		t.Fatalf("encoded script has no expandable here-string:\n%s", script)
	}
	payload := script[start+2 : end]
	if i := unescapedPowerShellDollar(payload); i >= 0 {
		t.Fatalf("here-string payload has an unescaped $ at offset %d:\n%s", i, payload)
	}
	for _, want := range []string{"`$(whoami)", "`$env:USERNAME", "```$(calc.exe)", "back``tick"} {
		if !strings.Contains(payload, want) {
			t.Fatalf("here-string payload missing escaped form %q:\n%s", want, payload)
		}
	}
}

// unescapedPowerShellDollar returns the offset of the first $ that PowerShell
// would interpolate, i.e. one not introduced by a backtick escape.
func unescapedPowerShellDollar(script string) int {
	for i := 0; i < len(script); i++ {
		switch script[i] {
		case '`':
			i++
		case '$':
			return i
		}
	}
	return -1
}

func decodeWindowsToastScript(t *testing.T, encoded string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("encoded command is not base64: %v", err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("encoded command has odd byte length %d, want UTF-16LE", len(raw))
	}
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i < len(raw); i += 2 {
		units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
	}
	return string(utf16.Decode(units))
}

func TestDesktopNotifierRunsPlatformCommand(t *testing.T) {
	var called bool
	notifier := Desktop{
		goos: "linux",
		lookPath: func(name string) (string, error) {
			if name != "notify-send" {
				t.Fatalf("lookPath name = %q, want notify-send", name)
			}
			return "/usr/bin/notify-send", nil
		},
		runCommand: func(ctx context.Context, path string, args ...string) error {
			called = true
			if path != "/usr/bin/notify-send" {
				t.Fatalf("runCommand path = %q, want /usr/bin/notify-send", path)
			}
			if len(args) == 0 || args[len(args)-1] != "15 raiders" {
				t.Fatalf("runCommand args = %#v, want notification body", args)
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("runCommand context has no deadline")
			}
			return nil
		},
	}

	if err := notifier.Notify(context.Background(), Notification{Title: "Raid in #example", Body: "15 raiders"}); err != nil {
		t.Fatalf("Notify returned error: %v", err)
	}
	if !called {
		t.Fatal("desktop command was not called")
	}
}

func TestDesktopNotifierReportsMissingCommand(t *testing.T) {
	missing := errors.New("notify-send missing")
	notifier := Desktop{
		goos: "linux",
		lookPath: func(string) (string, error) {
			return "", missing
		},
	}

	err := notifier.Notify(context.Background(), Notification{Title: "Raid in #example", Body: "15 raiders"})
	if !errors.Is(err, missing) {
		t.Fatalf("Notify error = %v, want %v so the caller can fall back", err, missing)
	}
}

func TestDesktopNotifierSanitizesNotificationText(t *testing.T) {
	var gotArgs []string
	notifier := Desktop{
		goos:    "linux",
		timeout: time.Second,
		lookPath: func(string) (string, error) {
			return "/usr/bin/notify-send", nil
		},
		runCommand: func(_ context.Context, _ string, args ...string) error {
			gotArgs = append([]string(nil), args...)
			return nil
		},
	}

	err := notifier.Notify(context.Background(), Notification{
		Title: "Raid\rin\n#example",
		Body:  "token=oauth:secret-token\n15 raiders",
	})
	if err != nil {
		t.Fatalf("Notify returned error: %v", err)
	}

	joined := strings.Join(gotArgs, " ")
	if strings.Contains(joined, "\n") || strings.Contains(joined, "\r") {
		t.Fatalf("notification args contain control characters: %#v", gotArgs)
	}
	if strings.Contains(joined, "secret-token") || !strings.Contains(joined, "<redacted>") {
		t.Fatalf("notification args not redacted: %#v", gotArgs)
	}
}

func TestSanitizeSystemNotificationTextCutsWholeGraphemeClusters(t *testing.T) {
	const family = "\U0001F468\u200D\U0001F469\u200D\U0001F467" // one cluster, two cells
	const accented = "e\u0301"                                  // one cluster, one cell
	lead := strings.Repeat("a", 92)
	tests := []struct {
		name  string
		value string
		cells int
		want  string
	}{
		{name: "fits", value: "Raid in #example", cells: 96, want: "Raid in #example"},
		{name: "drops a wide cluster that would cross the limit", value: lead + family + "tail", cells: 96, want: lead + "..."},
		{name: "keeps a combining accent with its letter", value: lead + accented + "tail", cells: 96, want: lead + accented + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := secret.SanitizeNotificationText(tt.value, tt.cells, termtext.Truncate); got != tt.want {
				t.Fatalf("SanitizeNotificationText(%q, %d) = %q, want %q", tt.value, tt.cells, got, tt.want)
			}
		})
	}
}

func TestDesktopNotificationCommandInsertsDoubleDashBeforeHyphenArgs(t *testing.T) {
	const (
		title = "--urgency=critical"
		body  = "-e do shell script"
	)
	for _, goos := range []string{"darwin", "linux", "freebsd", "netbsd", "openbsd"} {
		t.Run(goos, func(t *testing.T) {
			_, args, ok := desktopNotificationCommand(goos, title, body)
			if !ok {
				t.Fatalf("desktopNotificationCommand(%q) returned ok=false", goos)
			}
			if len(args) < 3 {
				t.Fatalf("args too short: %#v", args)
			}
			tail := args[len(args)-3:]
			if tail[0] != "--" || tail[1] != title || tail[2] != body {
				t.Fatalf("args tail = %#v, want [-- %q %q]", tail, title, body)
			}
		})
	}
	_, args, ok := desktopNotificationCommand("linux", "-u", "")
	if !ok || len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != "-u" {
		t.Fatalf("linux empty-body args = %#v ok=%v, want [-- -u] tail", args, ok)
	}
}

func TestSanitizeSystemNotificationTextStripsControlsAndBidiBeforeRedacting(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		forbidden []string
		wantSub   string
	}{
		{
			name:      "escape-split oauth token",
			input:     "leak oa\x1buth:secret-token here",
			forbidden: []string{"\x1b", "secret-token"},
			wantSub:   "<redacted>",
		},
		{
			name:      "bidi-split access_token",
			input:     "access_\u202etoken=secret-val\u202c done",
			forbidden: []string{"\u202e", "\u202c", "secret-val"},
			wantSub:   "<redacted>",
		},
		{
			name:      "bidi override in plain text",
			input:     "Raid \u202ein\u202c   #example",
			forbidden: []string{"\u202e", "\u202c"},
			wantSub:   "Raid in #example",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := secret.SanitizeNotificationText(tt.input, secret.NotificationBodyCells, termtext.Truncate)
			for _, bad := range tt.forbidden {
				if strings.Contains(got, bad) {
					t.Errorf("SanitizeNotificationText(%q) = %q, contains forbidden %q", tt.input, got, bad)
				}
			}
			if !strings.Contains(got, tt.wantSub) {
				t.Errorf("SanitizeNotificationText(%q) = %q, want substring %q", tt.input, got, tt.wantSub)
			}
		})
	}
}

func TestDesktopNotifierAvailable(t *testing.T) {
	found := Desktop{
		goos: "linux",
		lookPath: func(name string) (string, error) {
			if name != "notify-send" {
				t.Fatalf("lookPath name = %q, want notify-send", name)
			}
			return "/usr/bin/notify-send", nil
		},
	}
	if !found.Available() {
		t.Fatal("Available() = false when notify-send is on PATH, want true")
	}

	missing := Desktop{
		goos: "linux",
		lookPath: func(string) (string, error) {
			return "", errors.New("not found")
		},
	}
	if missing.Available() {
		t.Fatal("Available() = true when notify-send is missing, want false")
	}

	unsupported := Desktop{goos: "plan9"}
	if unsupported.Available() {
		t.Fatal("Available() = true on unsupported platform, want false")
	}
}

func TestDesktopAndTerminalShareSanitizedHostilePayload(t *testing.T) {
	var gotArgs []string
	notifier := Desktop{
		goos: "linux",
		lookPath: func(string) (string, error) {
			return "/usr/bin/notify-send", nil
		},
		runCommand: func(_ context.Context, _ string, args ...string) error {
			gotArgs = append([]string(nil), args...)
			return nil
		},
	}

	rawTitle := "9;4;3;50\x1b]9;evil\x07 \u202eRaid\u202c in #example"
	rawBody := "oa\x1buth:fake-secret-token \x9b31m\u20669;2;inject\u2029\x00"
	if err := notifier.Notify(context.Background(), Notification{Title: rawTitle, Body: rawBody}); err != nil {
		t.Fatalf("Notify returned error: %v", err)
	}
	if len(gotArgs) < 3 {
		t.Fatalf("args too short: %#v", gotArgs)
	}
	deskTitle, deskBody := gotArgs[len(gotArgs)-2], gotArgs[len(gotArgs)-1]
	termTitle, termBody := secret.TerminalNotificationPayload(rawTitle, rawBody, termtext.Truncate)

	if !strings.HasPrefix(termTitle, secret.TerminalNotificationPrefix) {
		t.Fatalf("termTitle = %q, want prefix %q", termTitle, secret.TerminalNotificationPrefix)
	}
	if got := strings.TrimPrefix(termTitle, secret.TerminalNotificationPrefix); got != deskTitle {
		t.Errorf("terminal title without prefix = %q, want desktop title %q", got, deskTitle)
	}
	if termBody != deskBody {
		t.Errorf("terminal body = %q, want desktop body %q", termBody, deskBody)
	}
	for _, bad := range []string{"\x1b", "\x07", "\x00", "\x9b", "\u202e", "\u2066", "\u2029", "fake-secret-token"} {
		if strings.Contains(deskTitle, bad) || strings.Contains(deskBody, bad) {
			t.Errorf("sanitised desktop payload contains forbidden %q: title=%q body=%q", bad, deskTitle, deskBody)
		}
	}
	if !strings.Contains(deskBody, secret.RedactedSecret) {
		t.Errorf("deskBody = %q, want %q", deskBody, secret.RedactedSecret)
	}
}
