package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMockShellKeyboardMessageFiltersPreserveChannelState(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "twi_bot"
	h := newMockHarness(t, "example", cfg, nil)
	ch := h.channel("example")
	ch.timeline.seedSettled(filterTestMessages("example"))
	ch.timeline.unread = 4
	h.setComposer("draft text")
	h.setReply(replyContextFromMessage(h.messages()[0]))
	beforeReply := *h.reply()

	if cmd := h.typeText("1"); cmd != nil {
		t.Fatalf("mention filter toggle returned command %#v, want nil without asset services", cmd)
	}
	if !h.filters().Enabled(timeline.MessageFilterMentions) {
		t.Fatal("mention filter is not active after keyboard toggle")
	}
	if got, want := len(h.messages()), 5; got != want {
		t.Fatalf("message history length = %d, want %d", got, want)
	}
	if got, want := ch.timeline.unread, 4; got != want {
		t.Fatalf("unread count = %d, want preserved %d", got, want)
	}
	if got, want := h.composer(), "draft text"; got != want {
		t.Fatalf("composer draft = %q, want %q", got, want)
	}
	if h.reply() == nil || *h.reply() != beforeReply {
		t.Fatalf("reply selection = %#v, want preserved %#v", h.reply(), beforeReply)
	}
	if selected, ok := selectedInspectMessage(h.m); !ok || selected.ID != "ordinary-1" {
		t.Fatalf("selected inspect message = %#v, %v; want hidden ordinary selection preserved", selected, ok)
	}

	rendered := ansi.Strip(strings.Join(h.chatRows(), "\n"))
	if !strings.Contains(rendered, "hello @twi_bot") {
		t.Fatalf("mention-filtered chat missing mention:\n%s", rendered)
	}
	for _, hidden := range []string{"ordinary viewer chatter", "vip update", "slow mode enabled", "connection failed"} {
		if strings.Contains(rendered, hidden) {
			t.Fatalf("mention-filtered chat still contains %q:\n%s", hidden, rendered)
		}
	}

	if cmd := h.typeText("1"); cmd != nil {
		t.Fatalf("mention filter toggle-off returned command %#v, want nil without asset services", cmd)
	}
	if h.filters().Active() {
		t.Fatalf("filters after toggle-off = %q, want none", h.filters().Summary())
	}
	if rendered := ansi.Strip(strings.Join(h.chatRows(), "\n")); !strings.Contains(rendered, "ordinary viewer chatter") || !strings.Contains(rendered, "hello @twi_bot") {
		t.Fatalf("unfiltered chat missing restored history:\n%s", rendered)
	}
}

func TestMockShellComposerFocusedNumbersDoNotToggleMessageFilters(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.m.focus = focusComposer

	for _, r := range []rune{'1', '2', '3', '4', '0'} {
		if cmd := h.typeText(string(r)); cmd != nil {
			t.Fatalf("composer numeric key %q returned command %#v, want nil", r, cmd)
		}
	}

	if got, want := h.composer(), "12340"; got != want {
		t.Fatalf("composer text after numeric input = %q, want %q", got, want)
	}
	if h.filters().Active() {
		t.Fatalf("message filters after composer numeric input = %q, want none", h.filters().Summary())
	}
}

func TestCommandPaletteTogglesAndResetsMessageFilters(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.channel("example").timeline.seedSettled(filterTestMessages("example"))
	h.setComposer("draft")
	h.setReply(replyContextFromMessage(h.messages()[0]))
	beforeReply := *h.reply()

	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	h.typeText("roles")
	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatalf("palette role filter returned command %#v, want nil without asset services", cmd)
	}
	if !h.filters().Enabled(timeline.MessageFilterRoles) {
		t.Fatal("role filter is not active after palette command")
	}
	rendered := ansi.Strip(strings.Join(h.chatRows(), "\n"))
	if !strings.Contains(rendered, "vip update") {
		t.Fatalf("role-filtered chat missing role message:\n%s", rendered)
	}
	for _, hidden := range []string{"ordinary viewer chatter", "hello @twi_bot", "slow mode enabled", "connection failed"} {
		if strings.Contains(rendered, hidden) {
			t.Fatalf("role-filtered chat still contains %q:\n%s", hidden, rendered)
		}
	}

	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	h.typeText("reset filters")
	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatalf("palette reset filters returned command %#v, want nil without asset services", cmd)
	}
	if h.filters().Active() {
		t.Fatalf("filters after reset = %q, want none", h.filters().Summary())
	}
	if got, want := h.composer(), "draft"; got != want {
		t.Fatalf("composer draft after reset = %q, want %q", got, want)
	}
	if h.reply() == nil || *h.reply() != beforeReply {
		t.Fatalf("reply selection after reset = %#v, want %#v", h.reply(), beforeReply)
	}
	rendered = strings.Join(h.chatRows(), "\n")
	for _, want := range []string{"ordinary viewer chatter", "vip update", "slow mode enabled", "connection failed"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("reset chat missing %q:\n%s", want, rendered)
		}
	}
}

func TestMessageFilterTogglesPreserveActiveSendQueueAndFeedback(t *testing.T) {
	client := livechattest.NewFake(2)
	h := newLiveHarness(t, "example", config.Default(), client)
	h.channel("example").timeline.seedSettled(filterTestMessages("example"))
	h.m.focus = focusComposer
	h.setComposer("first message")

	if firstCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); firstCmd == nil {
		t.Fatal("first Enter returned nil command, want active send command")
	}
	h.setComposer("second message")
	if secondCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); secondCmd != nil {
		t.Fatalf("second Enter returned command %#v while first send active, want queued only", secondCmd)
	}

	before := h.sending()
	if before.active == nil || len(before.queue) != 1 {
		t.Fatalf("send setup active=%#v queue=%#v, want one active and one queued", before.active, before.queue)
	}
	activeID := before.active.ID
	activeText := before.active.Text
	queuedID := before.queue[0].ID
	queuedText := before.queue[0].Text
	sendState := before.state
	feedback := before.feedback

	h.m.focus = focusChat
	for _, r := range []rune{'1', '1'} {
		if cmd := h.typeText(string(r)); cmd != nil {
			t.Fatalf("filter toggle %q returned command %#v without asset services, want nil", r, cmd)
		}
		after := h.sending()
		if after.active == nil || after.active.ID != activeID || after.active.Text != activeText {
			t.Fatalf("activeSend after filter toggle %q = %#v, want id=%d text=%q", r, after.active, activeID, activeText)
		}
		if len(after.queue) != 1 || after.queue[0].ID != queuedID || after.queue[0].Text != queuedText {
			t.Fatalf("sendQueue after filter toggle %q = %#v, want id=%d text=%q", r, after.queue, queuedID, queuedText)
		}
		if after.state != sendState || after.feedback != feedback {
			t.Fatalf("send status after filter toggle %q = %q/%q, want %q/%q", r, after.state, after.feedback, sendState, feedback)
		}
	}
}

func TestMessageFiltersArePerChannelAcrossSwitching(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "twi_bot"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	alpha := h.m.channels.ensure("alpha")
	beta := h.m.channels.ensure("beta")
	alpha.timeline.seedSettled(filterTestMessages("alpha"))
	beta.timeline.seedSettled(filterTestMessages("beta"))
	beta.timeline.messages[0].Text = "beta ordinary chatter"
	beta.timeline.messages[1].Text = "beta hello @twi_bot"
	beta.timeline.messages[1].Fragments = []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@twi_bot"}}
	beta.timeline.messages[2].Text = "beta vip update"

	h.typeText("1")
	if !alpha.messageFilters.Enabled(timeline.MessageFilterMentions) {
		t.Fatal("alpha mention filter is not active")
	}
	if beta.messageFilters.Active() {
		t.Fatalf("beta filters = %q, want none before switching", beta.messageFilters.Summary())
	}

	h.typeText("]")
	if got, want := activeChannelName(h.m), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if h.filters().Active() {
		t.Fatalf("beta filters after switch = %q, want none", h.filters().Summary())
	}
	if view := h.view(); !strings.Contains(view, "beta ordinary chatter") || !strings.Contains(view, "beta vip update") {
		t.Fatalf("unfiltered beta view missing messages:\n%s", view)
	}

	h.typeText("2")
	if !beta.messageFilters.Enabled(timeline.MessageFilterRoles) {
		t.Fatal("beta role filter is not active")
	}
	if view := h.view(); !strings.Contains(view, "beta vip update") || strings.Contains(view, "beta ordinary chatter") {
		t.Fatalf("role-filtered beta view mismatch:\n%s", view)
	}

	h.typeText("[")
	if got, want := activeChannelName(h.m), "alpha"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if !h.filters().Enabled(timeline.MessageFilterMentions) {
		t.Fatalf("alpha filters after return = %q, want mentions", h.filters().Summary())
	}
	if view := h.view(); !strings.Contains(view, "hello @twi_bot") || strings.Contains(view, "ordinary viewer chatter") {
		t.Fatalf("mention-filtered alpha view mismatch:\n%s", view)
	}

	h.typeText("0")
	if h.filters().Active() {
		t.Fatalf("alpha filters after reset = %q, want none", h.filters().Summary())
	}
	h.typeText("]")
	if !h.filters().Enabled(timeline.MessageFilterRoles) {
		t.Fatalf("beta filters after alpha reset = %q, want roles still active", h.filters().Summary())
	}
}

func TestMessageFiltersAllowKeyboardSelectionOfActiveReveal(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "twi_bot"
	h := newMockHarness(t, "example", cfg, nil)
	ch := h.channel("example")
	ch.timeline.seedSettled([]twitch.ChatMessage{filterTestMessages("example")[0]})
	h.filters().Toggle(timeline.MessageFilterMentions)

	revealing := filterTestMessages("example")[1]
	revealing.ID = "active-mention"
	if cmd := enqueueMessage(&h.m, revealing); cmd == nil {
		t.Fatal("enqueueMessage returned nil, want scheduled reveal for active mention")
	}
	if len(ch.timeline.activeMessages) == 0 {
		t.Fatal("active reveal message was not queued")
	}
	if rows := strings.Join(h.chatRows(), "\n"); strings.Contains(rows, "ordinary viewer chatter") {
		t.Fatalf("filtered active reveal rows include hidden static message:\n%s", rows)
	}

	if cmd := h.typeText("r"); cmd != nil {
		t.Fatalf("reply shortcut returned command %#v, want nil", cmd)
	}
	if h.reply() == nil || h.reply().MessageID != "active-mention" {
		t.Fatalf("replyTo after selecting active reveal = %#v, want active-mention", h.reply())
	}
	if got, want := h.focus(), focusComposer; got != want {
		t.Fatalf("focus after reply shortcut = %v, want %v", got, want)
	}
}

func TestMessageFiltersKeepNarrowAndWideLayoutsCoherent(t *testing.T) {
	for _, tt := range []struct {
		name   string
		width  int
		height int
	}{
		{name: "narrow", width: 36, height: 12},
		{name: "wide", width: 120, height: 24},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.channel("example").timeline.seedSettled(filterTestMessages("example"))
			h.filters().Toggle(timeline.MessageFilterMentions)

			h.resize(tt.width, tt.height)
			h.assertFits()
		})
	}
}

func filterTestMessages(channel string) []twitch.ChatMessage {
	startedAt := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	return []twitch.ChatMessage{
		{
			ID:          "ordinary-1",
			Channel:     channel,
			Timestamp:   startedAt,
			AuthorLogin: "viewer",
			DisplayName: "viewer",
			Text:        "ordinary viewer chatter",
			Type:        twitch.MessageTypeChat,
		},
		{
			ID:          "mention-1",
			Channel:     channel,
			Timestamp:   startedAt.Add(time.Second),
			AuthorLogin: "viewer",
			DisplayName: "viewer",
			Text:        "hello @twi_bot",
			Fragments: []twitch.MessageFragment{
				{Type: twitch.FragmentText, Text: "hello "},
				{Type: twitch.FragmentMention, Text: "@twi_bot"},
			},
			Type: twitch.MessageTypeChat,
		},
		{
			ID:          "role-1",
			Channel:     channel,
			Timestamp:   startedAt.Add(2 * time.Second),
			AuthorLogin: "vip_guest",
			DisplayName: "vip_guest",
			Badges:      []twitch.Badge{{SetID: "vip", ID: "1"}},
			Text:        "vip update",
			Type:        twitch.MessageTypeChat,
		},
		{
			ID:        "notice-1",
			Channel:   channel,
			Timestamp: startedAt.Add(3 * time.Second),
			Text:      "slow mode enabled",
			Type:      twitch.MessageTypeNotice,
		},
		{
			ID:        "error-1",
			Channel:   channel,
			Timestamp: startedAt.Add(4 * time.Second),
			Text:      "connection failed",
			Type:      twitch.MessageTypeSystem,
			RawTags:   map[string]string{"level": "error"},
		},
	}
}
