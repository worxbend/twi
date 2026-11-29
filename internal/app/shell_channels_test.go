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
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("example", cfg, client, nil)

	state := livechat.ConnectionState{
		Status:  livechat.ConnectionReconnecting,
		Channel: "example",
		Detail:  "Twitch requested reconnect",
		At:      time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
	}
	updated, _ := model.Update(chatClientConnectionStateMsg{state: state, ok: true})
	model = updated.(shellModel)
	if !strings.Contains(model.View().Content, "reconnecting") || !strings.Contains(model.View().Content, "Twitch requested reconnect") {
		t.Fatalf("view missing reconnect state:\n%s", model.View().Content)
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
	updated, cmd := model.Update(chatClientMessageMsg{message: msg, ok: true})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("client message did not schedule next client read")
	}
	if !strings.Contains(model.View().Content, "live shell message") {
		t.Fatalf("view missing live message:\n%s", model.View().Content)
	}

	updated, _ = model.Update(tea.WindowSizeMsg{Width: 64, Height: 12})
	if got, want := lineCount(updated.View().Content), 12; got != want {
		t.Fatalf("live shell line count = %d, want %d:\n%s", got, want, updated.View().Content)
	}
}

func TestLiveShellKeepsPerChannelHistoryStatusUnreadAndSwitching(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("alpha", cfg, client, nil)

	alphaState := livechat.ConnectionState{
		Status:  livechat.ConnectionConnected,
		Channel: "alpha",
		Detail:  "alpha connected",
		At:      time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
	}
	betaState := livechat.ConnectionState{
		Status:  livechat.ConnectionReconnecting,
		Channel: "beta",
		Detail:  "beta reconnecting",
		At:      time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC),
	}
	for _, state := range []livechat.ConnectionState{alphaState, betaState} {
		updated, _ := model.Update(chatClientConnectionStateMsg{state: state, ok: true})
		model = updated.(shellModel)
	}

	alphaMessage := mockIncomingMessage("alpha", "alpha-1", "alpha active history")
	betaMessage := mockIncomingMessage("beta", "beta-1", "beta inactive history")
	for _, msg := range []twitch.ChatMessage{alphaMessage, betaMessage} {
		updated, _ := model.Update(chatClientMessageMsg{message: msg, ok: true})
		model = updated.(shellModel)
	}

	alpha := model.channels.states[twitch.ChannelKey("alpha")]
	beta := model.channels.states[twitch.ChannelKey("beta")]
	if alpha == nil || beta == nil {
		t.Fatalf("channel states = %#v, want alpha and beta", model.channels.channelNames())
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
	if got, want := beta.timeline.unread, 1; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
	view := model.View().Content
	for _, want := range []string{"#alpha connected", "alpha connected", "unread=1", "alpha active history"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active alpha view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "beta inactive history") {
		t.Fatalf("inactive beta history leaked into alpha view:\n%s", view)
	}

	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("channel switch returned command %#v, want nil without visible assets", cmd)
	}
	if got, want := model.activeChannelName(), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got := beta.timeline.unread; got != 0 {
		t.Fatalf("beta unread after activation = %d, want 0", got)
	}
	view = model.View().Content
	for _, want := range []string{"#beta reconnecting", "beta reconnecting", "beta inactive history"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active beta view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "alpha active history") || strings.Contains(view, "unread=1") {
		t.Fatalf("alpha history or stale unread leaked into beta view:\n%s", view)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
	model = updated.(shellModel)
	if got, want := model.activeChannelName(), "alpha"; got != want {
		t.Fatalf("active channel after wrap = %q, want %q", got, want)
	}
	if view := model.View().Content; !strings.Contains(view, "alpha active history") || strings.Contains(view, "beta inactive history") {
		t.Fatalf("wrapped alpha view has wrong history:\n%s", view)
	}
}

func TestLiveShellRoutesInactiveMessagesWithoutStealingFocusOrScroll(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("alpha", cfg, client, nil)
	alpha := model.channels.ensure("alpha")
	beta := model.channels.ensure("beta")
	alpha.timeline.seedSettled(numberedMockMessages("alpha", 40))
	alpha.timeline.scrollOffset = 3
	model.focus = focusComposer
	alpha.composer.text = "active draft"

	updated, cmd := model.Update(chatClientMessageMsg{
		message: mockIncomingMessage("#beta", "beta-live-1", "beta stays inactive"),
		ok:      true,
	})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("client message did not schedule next client read")
	}
	if got, want := model.activeChannelName(), "alpha"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got, want := model.focus, focusComposer; got != want {
		t.Fatalf("focus = %v, want composer", got)
	}
	if got, want := alpha.timeline.scrollOffset, 3; got != want {
		t.Fatalf("alpha scrollOffset = %d, want %d", got, want)
	}
	if got, want := alpha.composer.text, "active draft"; got != want {
		t.Fatalf("alpha composerText = %q, want %q", got, want)
	}
	if got, want := beta.timeline.unread, 1; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
	if got, want := len(beta.timeline.messages), 1; got != want {
		t.Fatalf("beta messages = %d, want %d", got, want)
	}
	if got, want := beta.timeline.messages[0].Channel, "beta"; got != want {
		t.Fatalf("beta message channel = %q, want normalized %q", got, want)
	}
	view := model.View().Content
	if !strings.Contains(view, "unread=1") {
		t.Fatalf("active view missing unread indicator:\n%s", view)
	}
	if strings.Contains(view, "beta stays inactive") {
		t.Fatalf("inactive beta message stole active view:\n%s", view)
	}
}

func TestLiveShellAppliesGlobalConnectionEventsToConfiguredChannels(t *testing.T) {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("alpha", cfg, client, nil)

	updated, _ := model.Update(chatClientConnectionStateMsg{
		state: livechat.ConnectionState{
			Status: livechat.ConnectionConnected,
			Detail: "joined Twitch IRC",
			At:     time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
		},
		ok: true,
	})
	model = updated.(shellModel)

	for _, channel := range []string{"alpha", "beta"} {
		state := model.channels.states[twitch.ChannelKey(channel)]
		if state == nil {
			t.Fatalf("missing channel state %q", channel)
		}
		if state.status.Status != livechat.ConnectionConnected || state.status.Channel != channel {
			t.Fatalf("%s status = %#v, want connected channel-scoped copy", channel, state.status)
		}
	}
}
