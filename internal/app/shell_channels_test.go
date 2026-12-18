package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestLiveShellConsumesClientMessagesAndConnectionStates(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newLiveHarness(t, "example", cfg, livechattest.NewFake(1))

	state := livechat.ConnectionState{
		Status:  livechat.ConnectionReconnecting,
		Channel: "example",
		Detail:  "Twitch requested reconnect",
		At:      time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
	}
	h.send(chatClientConnectionStateMsg{state: state, ok: true})
	if view := h.view(); !strings.Contains(view, "reconnecting") || !strings.Contains(view, "Twitch requested reconnect") {
		t.Fatalf("view missing reconnect state:\n%s", view)
	}

	msg := twitch.ChatMessage{
		ID:          "live-shell-1",
		Channel:     "example",
		Timestamp:   time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC),
		AuthorLogin: "viewer",
		DisplayName: "viewer",
		Text:        "live shell message",
		Type:        twitch.MessageTypeChat,
	}
	cmd := h.send(chatClientMessageMsg{message: msg, ok: true})
	if cmd == nil {
		t.Fatal("client message did not schedule next client read")
	}
	if view := h.view(); !strings.Contains(view, "live shell message") {
		t.Fatalf("view missing live message:\n%s", view)
	}

	h.resize(64, 12)
	if got, want := lineCount(h.view()), 12; got != want {
		t.Fatalf("live shell line count = %d, want %d:\n%s", got, want, h.view())
	}
}

func seedTwoChannelLiveHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newLiveHarness(t, "alpha", cfg, livechattest.NewFake(1))

	for _, state := range []livechat.ConnectionState{
		{Status: livechat.ConnectionConnected, Channel: "alpha", Detail: "alpha connected", At: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)},
		{Status: livechat.ConnectionReconnecting, Channel: "beta", Detail: "beta reconnecting", At: time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC)},
	} {
		h.send(chatClientConnectionStateMsg{state: state, ok: true})
	}
	for _, msg := range []twitch.ChatMessage{
		mockIncomingMessage("alpha", "alpha-1", "alpha active history"),
		mockIncomingMessage("beta", "beta-1", "beta inactive history"),
	} {
		h.send(chatClientMessageMsg{message: msg, ok: true})
	}
	return h
}

func assertChannelHistoriesIsolated(t *testing.T, h *shellHarness) {
	t.Helper()
	alpha, beta := h.channel("alpha"), h.channel("beta")
	if alpha == nil || beta == nil {
		t.Fatalf("channel states = %#v, want alpha and beta", harnessChannelNames(h))
	}
	if got, want := len(alpha.timeline.messages), 1; got != want {
		t.Fatalf("alpha history length = %d, want %d: %#v", got, want, alpha.timeline.messages)
	}
	if got, want := len(beta.timeline.messages), 1; got != want {
		t.Fatalf("beta history length = %d, want %d: %#v", got, want, beta.timeline.messages)
	}
	if !messagesContainText(alpha.timeline.messages, "alpha active history") || messagesContainText(alpha.timeline.messages, "beta inactive history") {
		t.Fatalf("alpha history not isolated: %#v", alpha.timeline.messages)
	}
	if !messagesContainText(beta.timeline.messages, "beta inactive history") || messagesContainText(beta.timeline.messages, "alpha active history") {
		t.Fatalf("beta history not isolated: %#v", beta.timeline.messages)
	}
	if got, want := harnessUnreadCount(h, "beta"), 1; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
}

func TestLiveShellKeepsPerChannelHistoryStatusUnreadAndSwitching(t *testing.T) {
	h := seedTwoChannelLiveHarness(t)
	assertChannelHistoriesIsolated(t, h)

	view := h.view()
	for _, want := range []string{"#alpha ", "● connected", "alpha connected", "1 unread", "alpha active history"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active alpha view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "beta inactive history") {
		t.Fatalf("inactive beta history leaked into alpha view:\n%s", view)
	}

	if cmd := h.press(tea.KeyPressMsg{Text: "]"}); cmd != nil {
		t.Fatalf("channel switch returned command %#v, want nil without visible assets", cmd)
	}
	if got, want := harnessActiveChannel(h), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got := harnessUnreadCount(h, "beta"); got != 0 {
		t.Fatalf("beta unread after activation = %d, want 0", got)
	}
	view = h.view()
	for _, want := range []string{"#beta ", "● reconnecting", "beta reconnecting", "beta inactive history"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active beta view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "alpha active history") || strings.Contains(view, "1 unread") {
		t.Fatalf("alpha history or stale unread leaked into beta view:\n%s", view)
	}

	h.press(tea.KeyPressMsg{Text: "]"})
	if got, want := harnessActiveChannel(h), "alpha"; got != want {
		t.Fatalf("active channel after wrap = %q, want %q", got, want)
	}
	if view := h.view(); !strings.Contains(view, "alpha active history") || strings.Contains(view, "beta inactive history") {
		t.Fatalf("wrapped alpha view has wrong history:\n%s", view)
	}
}

func TestLiveShellRoutesInactiveMessagesWithoutStealingFocusOrScroll(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newLiveHarness(t, "alpha", cfg, livechattest.NewFake(1))
	harnessSeedSettled(h, numberedMockMessages("alpha", 40))
	harnessSetScroll(h, 3)
	focusComposerByKey(h)
	h.setComposer("active draft")

	cmd := h.send(chatClientMessageMsg{
		message: mockIncomingMessage("#beta", "beta-live-1", "beta stays inactive"),
		ok:      true,
	})
	if cmd == nil {
		t.Fatal("client message did not schedule next client read")
	}
	if got, want := harnessActiveChannel(h), "alpha"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got, want := h.focus(), focusComposer; got != want {
		t.Fatalf("focus = %v, want composer", got)
	}
	if got, want := h.scroll(), 3; got != want {
		t.Fatalf("alpha scrollOffset = %d, want %d", got, want)
	}
	if got, want := h.composer(), "active draft"; got != want {
		t.Fatalf("alpha composerText = %q, want %q", got, want)
	}
	if got, want := harnessUnreadCount(h, "beta"), 1; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
	beta := h.channel("beta")
	if got, want := len(beta.timeline.messages), 1; got != want {
		t.Fatalf("beta messages = %d, want %d", got, want)
	}
	if got, want := beta.timeline.messages[0].Channel, "beta"; got != want {
		t.Fatalf("beta message channel = %q, want normalized %q", got, want)
	}
	view := h.view()
	if !strings.Contains(view, "1 unread") {
		t.Fatalf("active view missing unread indicator:\n%s", view)
	}
	if strings.Contains(view, "beta stays inactive") {
		t.Fatalf("inactive beta message stole active view:\n%s", view)
	}
}

func TestLiveShellAppliesGlobalConnectionEventsToConfiguredChannels(t *testing.T) {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newLiveHarness(t, "alpha", cfg, livechattest.NewFake(1))

	h.send(chatClientConnectionStateMsg{
		state: livechat.ConnectionState{
			Status: livechat.ConnectionConnected,
			Detail: "joined Twitch IRC",
			At:     time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
		},
		ok: true,
	})

	for _, channel := range []string{"alpha", "beta"} {
		state := h.channel(channel)
		if state == nil {
			t.Fatalf("missing channel state %q", channel)
		}
		if state.status.Status != livechat.ConnectionConnected || state.status.Channel != channel {
			t.Fatalf("%s status = %#v, want connected channel-scoped copy", channel, state.status)
		}
	}
}
