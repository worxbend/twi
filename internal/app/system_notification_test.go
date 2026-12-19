package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

func TestLiveShellNotifiesSystemEventWhenComposerFocused(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})
	h.resize(120, defaultShellHeight)
	focusComposerByKey(h)

	cmd := h.send(chatClientMessageMsg{message: raidSystemEventMessage("example"), ok: true})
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
	if h.m.notifications.Last == nil || h.m.notifications.Last.Title != "Raid in #example" {
		t.Fatalf("last notification = %#v, want raid summary", h.m.notifications.Last)
	}
	if !strings.Contains(h.view(), "notify Raid in #example") {
		t.Fatalf("view missing notification summary:\n%s", h.view())
	}
}

func TestLiveShellNotifiesSystemEventWhenTerminalBlurred(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})

	h.send(tea.BlurMsg{})
	cmd := h.send(chatArrived(raidSystemEventMessage("example")))
	if cmd == nil {
		t.Fatal("blurred system event returned nil command, want notification command")
	}
	cmd()
	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}

	h.send(tea.FocusMsg{})
	if !h.m.terminalFocused {
		t.Fatal("terminalFocused = false after FocusMsg, want true")
	}
}

func TestLiveShellNotifiesSystemEventForInactiveChannel(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "alpha", cfg, nil, ClientOptions{SystemNotifier: notifier})

	cmd := h.send(chatArrived(raidSystemEventMessage("beta")))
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
	if got, want := harnessUnreadCount(h, "beta"), 1; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
}

func TestLiveShellDoesNotNotifyActiveSystemEventWhenChatFocused(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})

	if cmd := h.send(chatArrived(raidSystemEventMessage("example"))); cmd != nil {
		t.Fatalf("active focused system event returned command %#v, want nil", cmd)
	}
	if len(notifier.notifications) != 0 {
		t.Fatalf("notifications = %#v, want none", notifier.notifications)
	}
	if h.m.notifications.Last != nil {
		t.Fatalf("last notification = %#v, want nil", h.m.notifications.Last)
	}
}

func TestLiveShellDoesNotNotifyPlainNoticeWhenComposerFocused(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})
	focusComposerByKey(h)

	cmd := h.send(chatArrived(twitch.ChatMessage{
		ID:      "notice-1",
		Channel: "example",
		Text:    "routine Twitch notice",
		Type:    twitch.MessageTypeNotice,
	}))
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
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"example", "beta"} // the raid lands in open, inactive #beta
	notifier := &appFakeSystemNotifier{err: errors.New("notify-send missing")}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})

	h.run(h.send(chatArrived(raidSystemEventMessage("beta"))))

	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}
	if !slices.Contains(h.delivered, tea.Msg(tea.RawMsg{Msg: widget.TerminalBell})) {
		t.Fatalf("delivered = %#v, want a raw terminal bell", h.delivered)
	}
}

func TestLiveShellDoesNotRingBellWhenNotifierSucceeds(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"example", "beta"} // the raid lands in open, inactive #beta
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "example", cfg, nil, ClientOptions{SystemNotifier: notifier})

	h.run(h.send(chatArrived(raidSystemEventMessage("beta"))))

	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications = %d, want %d", got, want)
	}
	if slices.Contains(h.delivered, tea.Msg(tea.RawMsg{Msg: widget.TerminalBell})) {
		t.Fatalf("delivered = %#v, want no bell after a desktop notification", h.delivered)
	}
}

func giftSystemEventMessage(channel string, n int) twitch.ChatMessage {
	return twitch.ChatMessage{
		ID:            fmt.Sprintf("gift-%d", n),
		Channel:       channel,
		Text:          fmt.Sprintf("gifter gifted a sub to viewer%d", n),
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "subgift",
	}
}

func newBurstHarness(t *testing.T, clock *appFakeClock, notifier SystemNotifier) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta", "gamma"}
	h := newLiveHarnessWithOptions(t, "alpha", cfg, clock, ClientOptions{SystemNotifier: notifier})
	h.resize(160, 30)
	return h
}

// A gift bomb sends one USERNOTICE per gift. The first notifies at once; the
// rest of the burst becomes one summary when the window closes.
func TestLiveShellCoalescesABurstOfOneEventKind(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)}
	notifier := &appFakeSystemNotifier{}
	h := newBurstHarness(t, clock, notifier)

	h.run(h.send(chatArrived(giftSystemEventMessage("beta", 1))))
	for n := 2; n <= 12; n++ {
		h.send(chatArrived(giftSystemEventMessage("beta", n)))
	}
	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications during burst = %d, want %d", got, want)
	}
	if got, want := notifier.notifications[0].Title, "Gift subscription in #beta"; got != want {
		t.Fatalf("first notification title = %q, want %q", got, want)
	}

	clock.Add(widget.SystemNotificationWindow)
	held, _ := widget.SystemNotificationFromMessage(giftSystemEventMessage("beta", 2))
	h.run(h.send(widget.SystemNotificationFlushMsg{Held: held}))

	if got, want := len(notifier.notifications), 2; got != want {
		t.Fatalf("notifications after window = %d, want %d", got, want)
	}
	summary := notifier.notifications[1]
	if got, want := summary.Title, "Gift subscription x11 in #beta"; got != want {
		t.Fatalf("summary title = %q, want %q", got, want)
	}
	if summary.Body != "" {
		t.Fatalf("summary body = %q, want empty: one body cannot speak for 11 events", summary.Body)
	}
	if !strings.Contains(h.view(), "notify Gift subscription x11 in #beta") {
		t.Fatalf("status line missing summary:\n%s", h.view())
	}
}

func TestLiveShellDoesNotThrottleDifferentEventKinds(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)}
	notifier := &appFakeSystemNotifier{}
	h := newBurstHarness(t, clock, notifier)

	h.run(h.send(chatArrived(giftSystemEventMessage("beta", 1))))
	h.run(h.send(chatArrived(raidSystemEventMessage("beta"))))
	h.run(h.send(chatArrived(giftSystemEventMessage("gamma", 1))))

	if got, want := len(notifier.notifications), 3; got != want {
		t.Fatalf("notifications = %d, want %d (one per kind and channel)", got, want)
	}
}

type appAvailabilitySystemNotifier struct {
	*appFakeSystemNotifier
	available bool
}

func (n appAvailabilitySystemNotifier) Available() bool { return n.available }

func extractDeliveredTerminalNotification(t *testing.T, delivered []tea.Msg) (tea.Notification, bool) {
	t.Helper()
	wantType := reflect.TypeOf(tea.Notify("", "")())
	for _, msg := range delivered {
		if msg != nil && reflect.TypeOf(msg) == wantType {
			return reflect.ValueOf(msg).Convert(reflect.TypeFor[tea.Notification]()).Interface().(tea.Notification), true
		}
	}
	return tea.Notification{}, false
}

func TestLiveShellTerminalBackendEmitsPrefixedSanitizedNotification(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.NotificationBackend = config.NotificationBackendTerminal
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	notifier := &appFakeSystemNotifier{}
	h := newLiveHarnessWithOptions(t, "alpha", cfg, nil, ClientOptions{SystemNotifier: notifier})

	hostile := twitch.ChatMessage{
		ID:            "raid-hostile",
		Channel:       "beta",
		Text:          "9;4;3;50 \x1b]9;evil\x07\u202eoa\x1buth:fake-secret-1\u202c",
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "9;raid\x1b[31m",
	}
	h.run(h.send(chatArrived(hostile)))

	if len(notifier.notifications) != 0 {
		t.Fatalf("terminal backend invoked OS notifier %d times, want 0", len(notifier.notifications))
	}
	got, ok := extractDeliveredTerminalNotification(t, h.delivered)
	if !ok {
		t.Fatalf("delivered = %#v, want Bubble Tea terminal notification", h.delivered)
	}
	if !strings.HasPrefix(got.Title, secret.TerminalNotificationPrefix) {
		t.Fatalf("terminal title = %q, want prefix %q", got.Title, secret.TerminalNotificationPrefix)
	}
	if textsafe.NeedsSanitizing(got.Title) || textsafe.NeedsSanitizing(got.Body) {
		t.Fatalf("terminal payload needs sanitizing: %#v", got)
	}
	if strings.Contains(got.Body, "fake-secret-1") || !strings.Contains(got.Body, secret.RedactedSecret) {
		t.Fatalf("terminal body not redacted: %q", got.Body)
	}
	// Parity with the shared L0 helper used by notify.Desktop.
	base, _ := widget.SystemNotificationFromMessage(hostile)
	wantTitle, wantBody := secret.SanitizeNotification(base.Title, base.Body, termtext.Truncate)
	if strings.TrimPrefix(got.Title, secret.TerminalNotificationPrefix) != wantTitle || got.Body != wantBody {
		t.Fatalf("terminal payload = (%q, %q), want (%q, %q)", got.Title, got.Body, secret.TerminalNotificationPrefix+wantTitle, wantBody)
	}
	// View stays pure: no OSC 9/777/99 escape sequences in rendered view output.
	view := h.view()
	for _, osc := range []string{"\x1b]9;", "\x1b]777;", "\x1b]99;"} {
		if strings.Contains(view, osc) {
			t.Fatalf("View() emitted terminal notification sequence %q", osc)
		}
	}
}

func TestLiveShellTerminalBackendDeliversWithoutOSNotifierAndOnFlush(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)}
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.NotificationBackend = config.NotificationBackendTerminal
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newLiveHarnessWithOptions(t, "alpha", cfg, clock, ClientOptions{})

	h.run(h.send(chatArrived(giftSystemEventMessage("beta", 1))))
	for n := 2; n <= 4; n++ {
		h.send(chatArrived(giftSystemEventMessage("beta", n)))
	}
	h.delivered = nil
	clock.Add(widget.SystemNotificationWindow)
	held, _ := widget.SystemNotificationFromMessage(giftSystemEventMessage("beta", 2))
	h.run(h.send(widget.SystemNotificationFlushMsg{Held: held}))

	got, ok := extractDeliveredTerminalNotification(t, h.delivered)
	if !ok || got.Title != "twi: Gift subscription x3 in #beta" || got.Body != "" {
		t.Fatalf("flush terminal notification = %#v (ok=%v), want prefixed summary", got, ok)
	}
}

func TestLiveShellAutoBackendSelectsDesktopOrTerminal(t *testing.T) {
	t.Run("unavailable OS notifier routes to terminal", func(t *testing.T) {
		cfg := config.Default()
		cfg.UI.AnimationMode = "off"
		cfg.UI.NotificationBackend = config.NotificationBackendAuto
		cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
		base := &appFakeSystemNotifier{}
		h := newLiveHarnessWithOptions(t, "alpha", cfg, nil, ClientOptions{
			SystemNotifier: appAvailabilitySystemNotifier{appFakeSystemNotifier: base, available: false},
		})

		h.run(h.send(chatArrived(raidSystemEventMessage("beta"))))
		if len(base.notifications) != 0 {
			t.Fatalf("unavailable desktop notifier called %d times, want 0", len(base.notifications))
		}
		got, ok := extractDeliveredTerminalNotification(t, h.delivered)
		if !ok || got.Title != "twi: Raid in #beta" {
			t.Fatalf("auto unavailable delivered = %#v (ok=%v), want terminal raid", got, ok)
		}
	})

	t.Run("available OS notifier stays on desktop", func(t *testing.T) {
		cfg := config.Default()
		cfg.UI.AnimationMode = "off"
		cfg.UI.NotificationBackend = config.NotificationBackendAuto
		cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
		base := &appFakeSystemNotifier{}
		h := newLiveHarnessWithOptions(t, "alpha", cfg, nil, ClientOptions{
			SystemNotifier: appAvailabilitySystemNotifier{appFakeSystemNotifier: base, available: true},
		})

		h.run(h.send(chatArrived(raidSystemEventMessage("beta"))))
		if len(base.notifications) != 1 {
			t.Fatalf("available desktop notifier calls = %d, want 1", len(base.notifications))
		}
		if _, ok := extractDeliveredTerminalNotification(t, h.delivered); ok {
			t.Fatalf("available desktop success also emitted terminal notification: %#v", h.delivered)
		}
	})
}
