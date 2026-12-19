package widget

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/textsafe"
)

type stubDeliveryNotifier struct {
	available *bool
	err       error
	calls     []SystemNotification
}

func (n *stubDeliveryNotifier) Notify(ctx context.Context, notification SystemNotification) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.calls = append(n.calls, notification)
	return n.err
}

func (n *stubDeliveryNotifier) Available() bool {
	return n.available == nil || *n.available
}

type stubBasicNotifier struct {
	err   error
	calls []SystemNotification
}

func (n *stubBasicNotifier) Notify(ctx context.Context, notification SystemNotification) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.calls = append(n.calls, notification)
	return n.err
}

type notifyProbeModel struct {
	cmd tea.Cmd
}

func (m notifyProbeModel) Init() tea.Cmd {
	return tea.Sequence(m.cmd, func() tea.Msg { return tea.QuitMsg{} })
}

func (m notifyProbeModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m notifyProbeModel) View() tea.View                      { return tea.NewView("") }

func runTerminalNotifyProgram(t *testing.T, env []string, cmd tea.Cmd) string {
	t.Helper()
	var out bytes.Buffer
	p := tea.NewProgram(
		notifyProbeModel{cmd: cmd},
		tea.WithInput(nil),
		tea.WithOutput(&out),
		tea.WithEnvironment(env),
		tea.WithoutSignals(),
	)
	if _, err := p.Run(); err != nil {
		t.Fatalf("tea.Program.Run: %v", err)
	}
	return out.String()
}

func extractTeaNotification(t *testing.T, msg tea.Msg) (tea.Notification, bool) {
	t.Helper()
	if msg == nil {
		return tea.Notification{}, false
	}
	wantType := reflect.TypeOf(tea.Notify("", "")())
	if reflect.TypeOf(msg) != wantType {
		return tea.Notification{}, false
	}
	return reflect.ValueOf(msg).Convert(reflect.TypeFor[tea.Notification]()).Interface().(tea.Notification), true
}

func TestTerminalNotificationOSC9PreventsDigitPrefixAndEscapeInjection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		notif SystemNotification
	}{
		{
			name: "digit prefix and escape injection in title and body",
			notif: SystemNotification{
				Title: "9;4;3;50\x1b]9;0;pwn\x07\x1b[31m\u202eRaid\u202c",
				Body:  "oa\x1buth:fake-secret-99 \x9b31m\x9d9;evil\x9c \u20669;2;inject\x00",
			},
		},
		{
			name: "empty title with osc9 digit prefix body",
			notif: SystemNotification{
				Title: "\x1b\u202e\x07",
				Body:  "9;4;3;50 access_token=fake-secret-99",
			},
		},
	}

	digitOSC9 := regexp.MustCompile(`\x1b\]9;[0-9];`)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := runTerminalNotifyProgram(t, []string{"TERM_PROGRAM=iTerm.app"}, TerminalNotificationCommand(tc.notif))
			if !strings.Contains(raw, "\x1b]9;twi: ") {
				t.Fatalf("OSC 9 wire output missing fixed prefix %q: %q", "\x1b]9;twi: ", raw)
			}
			if digitOSC9.MatchString(raw) {
				t.Fatalf("OSC 9 wire output contains <digit>; prefix: %q", raw)
			}
			if got := strings.Count(raw, "\x1b]9;"); got != 1 {
				t.Fatalf("OSC 9 count = %d, want 1 (injected OSC?): %q", got, raw)
			}
			for _, bad := range []string{"fake-secret-99", "\u202e", "\u202c", "\u2066", "\x9b", "\x9d", "\x9c", "\x00"} {
				if strings.Contains(raw, bad) {
					t.Errorf("OSC 9 wire output contains forbidden %q: %q", bad, raw)
				}
			}
		})
	}
}

func TestTerminalNotificationOSC777OSC99AndTmuxSanitized(t *testing.T) {
	t.Parallel()
	hostile := SystemNotification{
		Title: "9;4;3;50\x1b]777;notify;fake;body\x07\u202eRaid",
		Body:  "access_\u202etoken=fake-secret-77\u202c;more\x1b\\",
	}

	// OSC 777 (WezTerm)
	osc777 := runTerminalNotifyProgram(t, []string{"TERM_PROGRAM=WezTerm"}, TerminalNotificationCommand(hostile))
	if !strings.Contains(osc777, "\x1b]777;notify;twi: ") {
		t.Fatalf("OSC 777 output missing prefixed notify sequence: %q", osc777)
	}
	if strings.Count(osc777, "\x1b]777;") != 1 {
		t.Fatalf("OSC 777 count != 1: %q", osc777)
	}
	assertNoLeakedHostileBytes(t, osc777, "fake-secret-77")

	// OSC 99 (Kitty)
	osc99 := runTerminalNotifyProgram(t, []string{"TERM=xterm-kitty"}, TerminalNotificationCommand(hostile))
	parts := extractOSC99Payloads(t, osc99)
	if len(parts) < 2 {
		t.Fatalf("OSC 99 decoded parts = %q, want title and body", parts)
	}
	if !strings.HasPrefix(parts[0], secret.TerminalNotificationPrefix) {
		t.Fatalf("OSC 99 decoded title = %q, want prefix %q", parts[0], secret.TerminalNotificationPrefix)
	}
	for _, part := range parts {
		assertNoLeakedHostileBytes(t, part, "fake-secret-77")
		if textsafe.NeedsSanitizing(part) {
			t.Errorf("OSC 99 decoded part still needs sanitizing: %q", part)
		}
	}

	// tmux passthrough over OSC 9
	tmux := runTerminalNotifyProgram(t, []string{"TERM_PROGRAM=iTerm.app", "TMUX=/tmp/tmux-1000/default,1,0"}, TerminalNotificationCommand(hostile))
	if !strings.Contains(tmux, "\x1bPtmux;\x1b\x1b]9;twi: ") {
		t.Fatalf("tmux passthrough output missing prefixed OSC 9: %q", tmux)
	}
	assertNoLeakedHostileBytes(t, tmux, "fake-secret-77")
}

func assertNoLeakedHostileBytes(t *testing.T, output, secretValue string) {
	t.Helper()
	if !utf8.ValidString(output) {
		t.Errorf("output is not valid UTF-8: %q", output)
	}
	for _, bad := range []string{secretValue, "\u202e", "\u202c", "\u2066", "\x9b", "\x9d", "\x9c", "\x00"} {
		if strings.Contains(output, bad) {
			t.Errorf("output contains forbidden %q: %q", bad, output)
		}
	}
}

func extractOSC99Payloads(t *testing.T, wire string) []string {
	t.Helper()
	re := regexp.MustCompile(`\x1b\]99;[^;]*;([A-Za-z0-9+/=]*)(?:\x1b\\|\x07)`)
	matches := re.FindAllStringSubmatch(wire, -1)
	decoded := make([]string, 0, len(matches))
	for _, match := range matches {
		data, err := base64.StdEncoding.DecodeString(match[1])
		if err != nil {
			t.Fatalf("decode OSC 99 payload %q: %v", match[1], err)
		}
		decoded = append(decoded, string(data))
	}
	return decoded
}

func TestDeliverSystemNotificationDesktopAndTerminalBackends(t *testing.T) {
	t.Parallel()
	notif := SystemNotification{Title: "Raid in #example", Body: "15 raiders"}

	t.Run("desktop default uses notifier and falls back to bell", func(t *testing.T) {
		n := &stubBasicNotifier{err: errors.New("missing")}
		cmd := DeliverSystemNotification(NotificationDelivery{Timeout: time.Second, Backend: config.NotificationBackendDesktop, Notifier: n}, notif)
		if got := cmd(); got != (tea.RawMsg{Msg: TerminalBell}) {
			t.Fatalf("desktop failure msg = %#v, want bell", got)
		}
		if len(n.calls) != 1 {
			t.Fatalf("desktop calls = %d, want 1", len(n.calls))
		}
	})

	t.Run("terminal bypasses notifier and prefixes twi", func(t *testing.T) {
		n := &stubBasicNotifier{}
		cmd := DeliverSystemNotification(NotificationDelivery{Timeout: time.Second, Backend: config.NotificationBackendTerminal, Notifier: n}, notif)
		got, ok := extractTeaNotification(t, cmd())
		if !ok || got.Title != "twi: Raid in #example" || got.Body != "15 raiders" {
			t.Fatalf("terminal notification = %#v (ok=%v), want prefixed raid", got, ok)
		}
		if len(n.calls) != 0 {
			t.Fatalf("terminal mode called desktop notifier %d times", len(n.calls))
		}
	})

	t.Run("unknown backend falls back to desktop", func(t *testing.T) {
		if cmd := DeliverSystemNotification(NotificationDelivery{Timeout: time.Second, Backend: "unknown"}, notif); cmd != nil {
			t.Fatalf("unknown backend with nil notifier = %v, want nil", cmd)
		}
	})
}

func TestDeliverSystemNotificationAutoBackend(t *testing.T) {
	t.Parallel()
	notif := SystemNotification{Title: "Raid in #example", Body: "15 raiders"}
	availFalse := false
	availTrue := true

	t.Run("uses desktop when available and succeeds", func(t *testing.T) {
		n := &stubDeliveryNotifier{available: &availTrue}
		cmd := DeliverSystemNotification(NotificationDelivery{Timeout: time.Second, Backend: config.NotificationBackendAuto, Notifier: n}, notif)
		if msg := cmd(); msg != nil {
			t.Fatalf("auto desktop success returned %#v, want nil", msg)
		}
		if len(n.calls) != 1 {
			t.Fatalf("desktop calls = %d, want 1", len(n.calls))
		}
	})

	t.Run("skips unavailable desktop notifier and emits terminal", func(t *testing.T) {
		n := &stubDeliveryNotifier{available: &availFalse}
		cmd := DeliverSystemNotification(NotificationDelivery{Timeout: time.Second, Backend: config.NotificationBackendAuto, Notifier: n}, notif)
		got, ok := extractTeaNotification(t, cmd())
		if !ok || got.Title != "twi: Raid in #example" {
			t.Fatalf("auto unavailable notification = %#v (ok=%v), want terminal", got, ok)
		}
		if len(n.calls) != 0 {
			t.Fatalf("unavailable notifier called %d times, want 0", len(n.calls))
		}
	})

	t.Run("falls back to terminal when desktop notify fails", func(t *testing.T) {
		n := &stubDeliveryNotifier{available: &availTrue, err: errors.New("no dbus")}
		var logged error
		cmd := DeliverSystemNotification(NotificationDelivery{
			Timeout: time.Second, Backend: config.NotificationBackendAuto, Notifier: n,
			OnError: func(_ context.Context, err error) { logged = err },
		}, notif)
		got, ok := extractTeaNotification(t, cmd())
		if !ok || got.Title != "twi: Raid in #example" {
			t.Fatalf("auto error fallback = %#v (ok=%v), want terminal notification", got, ok)
		}
		if logged == nil {
			t.Fatal("OnError was not called on desktop failure")
		}
	})

	t.Run("nil notifier emits terminal", func(t *testing.T) {
		cmd := DeliverSystemNotification(NotificationDelivery{Timeout: time.Second, Backend: config.NotificationBackendAuto}, notif)
		got, ok := extractTeaNotification(t, cmd())
		if !ok || got.Title != "twi: Raid in #example" {
			t.Fatalf("auto nil notifier = %#v (ok=%v), want terminal notification", got, ok)
		}
	})
}
