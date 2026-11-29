package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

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
	if model.notifications.last == nil || model.notifications.last.Title != "Raid in #example" {
		t.Fatalf("last notification = %#v, want raid summary", model.notifications.last)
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
	if model.notifications.last != nil {
		t.Fatalf("last notification = %#v, want nil", model.notifications.last)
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
	cfg.Features.AnimationMode = "off"
	cfg.DefaultChannels = []string{"alpha", "beta", "gamma"}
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

	h.run(h.send(mockIncomingMessageMsg{message: giftSystemEventMessage("beta", 1)}))
	for n := 2; n <= 12; n++ {
		h.send(mockIncomingMessageMsg{message: giftSystemEventMessage("beta", n)})
	}
	if got, want := len(notifier.notifications), 1; got != want {
		t.Fatalf("notifications during burst = %d, want %d", got, want)
	}
	if got, want := notifier.notifications[0].Title, "Gift subscription in #beta"; got != want {
		t.Fatalf("first notification title = %q, want %q", got, want)
	}

	clock.Add(systemNotificationWindow)
	held, _ := systemNotificationFromMessage(giftSystemEventMessage("beta", 2))
	h.run(h.send(systemNotificationFlushMsg{held: held}))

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
	if !strings.Contains(h.view(), "notify: Gift subscription x11 in #beta") {
		t.Fatalf("status line missing summary:\n%s", h.view())
	}
}

func TestLiveShellDoesNotThrottleDifferentEventKinds(t *testing.T) {
	clock := &appFakeClock{now: time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)}
	notifier := &appFakeSystemNotifier{}
	h := newBurstHarness(t, clock, notifier)

	h.run(h.send(mockIncomingMessageMsg{message: giftSystemEventMessage("beta", 1)}))
	h.run(h.send(mockIncomingMessageMsg{message: raidSystemEventMessage("beta")}))
	h.run(h.send(mockIncomingMessageMsg{message: giftSystemEventMessage("gamma", 1)}))

	if got, want := len(notifier.notifications), 3; got != want {
		t.Fatalf("notifications = %d, want %d (one per kind and channel)", got, want)
	}
}
