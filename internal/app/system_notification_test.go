package app

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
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
	notifier := desktopNotifier{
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

	if err := notifier.Notify(context.Background(), SystemNotification{Title: "Raid in #example", Body: "15 raiders"}); err != nil {
		t.Fatalf("Notify returned error: %v", err)
	}
	if !called {
		t.Fatal("desktop command was not called")
	}
}

func TestDesktopNotifierReportsMissingCommand(t *testing.T) {
	missing := errors.New("notify-send missing")
	notifier := desktopNotifier{
		goos: "linux",
		lookPath: func(string) (string, error) {
			return "", missing
		},
	}

	err := notifier.Notify(context.Background(), SystemNotification{Title: "Raid in #example", Body: "15 raiders"})
	if !errors.Is(err, missing) {
		t.Fatalf("Notify error = %v, want %v so the shell rings the bell", err, missing)
	}
}

func TestDesktopNotifierSanitizesNotificationText(t *testing.T) {
	var gotArgs []string
	notifier := desktopNotifier{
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

	err := notifier.Notify(context.Background(), SystemNotification{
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

func TestLiveShellNotifiesSystemEventWhenComposerFocused(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	model := newLiveModelWithClockAndOptions("example", cfg, nil, nil, ClientOptions{SystemNotifier: notifier})
	model.width = 120
	model.focus = focusComposer

	updated, cmd := model.Update(chatClientMessageMsg{message: raidSystemEventMessage("example"), ok: true})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("composer-focused live system event returned nil command, want notification command")
	}
	cmd()
	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}
	if got, want := notifier.notifications[0].EventID, "raid"; got != want {
		t.Fatalf("notification event = %q, want %q", got, want)
	}
	if model.lastSystemNotification == nil || model.lastSystemNotification.Title != "Raid in #example" {
		t.Fatalf("last notification = %#v, want raid summary", model.lastSystemNotification)
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "notify: Raid in #example") {
		t.Fatalf("view missing notification summary:\n%s", ansi.Strip(model.View().Content))
	}
}

func TestLiveShellNotifiesSystemEventWhenTerminalBlurred(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	model := newLiveModelWithClockAndOptions("example", cfg, nil, nil, ClientOptions{SystemNotifier: notifier})
	model.focus = focusChat

	updated, _ := model.Update(tea.BlurMsg{})
	model = updated.(shellModel)
	updated, cmd := model.Update(mockIncomingMessageMsg{message: raidSystemEventMessage("example")})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("blurred system event returned nil command, want notification command")
	}
	cmd()
	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}

	updated, _ = model.Update(tea.FocusMsg{})
	model = updated.(shellModel)
	if !model.terminalFocused {
		t.Fatal("terminalFocused = false after FocusMsg, want true")
	}
}

func TestLiveShellNotifiesSystemEventForInactiveChannel(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	cfg.DefaultChannels = []string{"alpha", "beta"}
	notifier := &appFakeSystemNotifier{}
	model := newLiveModelWithClockAndOptions("alpha", cfg, nil, nil, ClientOptions{SystemNotifier: notifier})
	model.focus = focusChat

	updated, cmd := model.Update(mockIncomingMessageMsg{message: raidSystemEventMessage("beta")})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("inactive-channel system event returned nil command, want notification command")
	}
	cmd()
	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}
	if got, want := notifier.notifications[0].Channel, "beta"; got != want {
		t.Fatalf("notification channel = %q, want %q", got, want)
	}
	if got, want := model.channels.ensure("beta").unread, 1; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
}

func TestLiveShellDoesNotNotifyActiveSystemEventWhenChatFocused(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	model := newLiveModelWithClockAndOptions("example", cfg, nil, nil, ClientOptions{SystemNotifier: notifier})
	model.focus = focusChat

	updated, cmd := model.Update(mockIncomingMessageMsg{message: raidSystemEventMessage("example")})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("active focused system event returned command %#v, want nil", cmd)
	}
	if len(notifier.notifications) != 0 {
		t.Fatalf("notifications = %#v, want none", notifier.notifications)
	}
	if model.lastSystemNotification != nil {
		t.Fatalf("last notification = %#v, want nil", model.lastSystemNotification)
	}
}

func TestLiveShellDoesNotNotifyPlainNoticeWhenComposerFocused(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	model := newLiveModelWithClockAndOptions("example", cfg, nil, nil, ClientOptions{SystemNotifier: notifier})
	model.focus = focusComposer

	updated, cmd := model.Update(mockIncomingMessageMsg{message: twitch.ChatMessage{
		ID:      "notice-1",
		Channel: "example",
		Text:    "routine Twitch notice",
		Type:    twitch.MessageTypeNotice,
	}})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("plain notice returned command %#v, want nil", cmd)
	}
	if len(notifier.notifications) != 0 {
		t.Fatalf("notifications = %#v, want none", notifier.notifications)
	}
}

// The fallback bell goes through Bubble Tea's raw output, which the runtime
// writes between frames; written straight to the terminal from a command
// goroutine it could land inside a frame's escape sequence.
func TestLiveShellRingsBellThroughProgramWhenNotifierFails(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{err: errors.New("notify-send missing")}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})

	h.run(h.send(mockIncomingMessageMsg{message: raidSystemEventMessage("beta")}))

	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}
	if !slices.Contains(h.delivered, tea.Msg(tea.RawMsg{Msg: terminalBell})) {
		t.Fatalf("delivered = %#v, want a raw terminal bell", h.delivered)
	}
}

func TestLiveShellDoesNotRingBellWhenNotifierSucceeds(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})

	h.run(h.send(mockIncomingMessageMsg{message: raidSystemEventMessage("beta")}))

	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}
	if slices.Contains(h.delivered, tea.Msg(tea.RawMsg{Msg: terminalBell})) {
		t.Fatalf("delivered = %#v, want no bell after a desktop notification", h.delivered)
	}
}
