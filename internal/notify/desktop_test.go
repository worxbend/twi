package notify

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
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
			if got := sanitizeSystemNotificationText(tt.value, tt.cells); got != tt.want {
				t.Fatalf("sanitizeSystemNotificationText(%q, %d) = %q, want %q", tt.value, tt.cells, got, tt.want)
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
			got := sanitizeSystemNotificationText(tt.input, bodyCells)
			for _, bad := range tt.forbidden {
				if strings.Contains(got, bad) {
					t.Errorf("sanitizeSystemNotificationText(%q) = %q, contains forbidden %q", tt.input, got, bad)
				}
			}
			if !strings.Contains(got, tt.wantSub) {
				t.Errorf("sanitizeSystemNotificationText(%q) = %q, want substring %q", tt.input, got, tt.wantSub)
			}
		})
	}
}
