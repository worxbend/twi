package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMessageFilterMatching(t *testing.T) {
	tests := []struct {
		name         string
		message      twitch.ChatMessage
		filter       messageFilter
		mentionLogin string
		want         bool
	}{
		{
			name: "mention matches configured user",
			message: twitch.ChatMessage{
				Text: "hello @twi_bot",
			},
			filter:       messageFilterMentions,
			mentionLogin: "twi_bot",
			want:         true,
		},
		{
			name: "mention matches adjacent mention after another mention",
			message: twitch.ChatMessage{
				Text: "@someone_else@twi_bot",
			},
			filter:       messageFilterMentions,
			mentionLogin: "twi_bot",
			want:         true,
		},
		{
			name: "mention rejects other users when configured",
			message: twitch.ChatMessage{
				Fragments: []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@someone_else"}},
			},
			filter:       messageFilterMentions,
			mentionLogin: "twi_bot",
			want:         false,
		},
		{
			name: "mention matches any mention without configured user",
			message: twitch.ChatMessage{
				Fragments: []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@viewer"}},
			},
			filter: messageFilterMentions,
			want:   true,
		},
		{
			name: "role matches broadcaster badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "broadcaster", ID: "1"}},
			},
			filter: messageFilterRoles,
			want:   true,
		},
		{
			name: "role matches moderator badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "moderator", ID: "1"}},
			},
			filter: messageFilterRoles,
			want:   true,
		},
		{
			name: "role matches vip badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "vip", ID: "1"}},
			},
			filter: messageFilterRoles,
			want:   true,
		},
		{
			name: "role rejects ordinary subscriber badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "subscriber", ID: "12"}},
			},
			filter: messageFilterRoles,
			want:   false,
		},
		{
			name: "notice matches notice rows",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeNotice,
				Text: "slow mode enabled",
			},
			filter: messageFilterNotices,
			want:   true,
		},
		{
			name: "notice matches system rows",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeSystem,
				Text: "system event",
			},
			filter: messageFilterNotices,
			want:   true,
		},
		{
			name: "error matches error-tagged system row",
			message: twitch.ChatMessage{
				Type:    twitch.MessageTypeSystem,
				Text:    "transport event",
				RawTags: map[string]string{"level": "error"},
			},
			filter: messageFilterErrors,
			want:   true,
		},
		{
			name: "error matches notice failure text",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeNotice,
				Text: "Twitch IRC authentication failed",
			},
			filter: messageFilterErrors,
			want:   true,
		},
		{
			name: "error matches normalized notice id without raw tags",
			message: twitch.ChatMessage{
				ID:   "login_failed",
				Type: twitch.MessageTypeNotice,
				Text: "Twitch IRC notice",
			},
			filter: messageFilterErrors,
			want:   true,
		},
		{
			name: "error rejects routine notice",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeNotice,
				Text: "slow mode enabled",
			},
			filter: messageFilterErrors,
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := messageMatchesFilter(tt.message, tt.filter, tt.mentionLogin); got != tt.want {
				t.Fatalf("messageMatchesFilter() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMessageFilterSetMatchesAnyEnabledFilter(t *testing.T) {
	filters := messageFilterSet(messageFilterMentions | messageFilterRoles)
	message := twitch.ChatMessage{
		ID:     "role-1",
		Badges: []twitch.Badge{{SetID: "vip", ID: "1"}},
		Text:   "plain role message",
	}

	if !filters.matches(message, "twi_bot") {
		t.Fatal("combined filter rejected role message, want OR matching")
	}

	filters = messageFilterSet(messageFilterMentions)
	if filters.matches(message, "twi_bot") {
		t.Fatal("mention-only filter matched role-only message")
	}
}

func TestMockShellKeyboardMessageFiltersPreserveChannelState(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "twi_bot"
	model := newMockModel("example", cfg)
	state := model.activeChannelState()
	state.timeline.seedSettled(filterTestMessages("example"))
	state.timeline.unread = 4
	state.composer.text = "draft text"
	state.composer.replyTo = replyContextFromMessage(state.timeline.messages[0])
	beforeReply := *state.composer.replyTo

	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{'1'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("mention filter toggle returned command %#v, want nil without asset services", cmd)
	}
	if !model.activeChannelState().messageFilters.enabled(messageFilterMentions) {
		t.Fatal("mention filter is not active after keyboard toggle")
	}
	if got, want := len(model.activeChannelState().timeline.messages), 5; got != want {
		t.Fatalf("message history length = %d, want %d", got, want)
	}
	if got, want := model.activeChannelState().timeline.unread, 4; got != want {
		t.Fatalf("unread count = %d, want preserved %d", got, want)
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composer draft = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("reply selection = %#v, want preserved %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}
	if selected, ok := model.selectedInspectMessage(); !ok || selected.ID != "ordinary-1" {
		t.Fatalf("selected inspect message = %#v, %v; want hidden ordinary selection preserved", selected, ok)
	}

	chatRows := ansi.Strip(strings.Join(model.chatRows(model.layout()), "\n"))
	if !strings.Contains(chatRows, "hello @twi_bot") {
		t.Fatalf("mention-filtered chat missing mention:\n%s", chatRows)
	}
	for _, hidden := range []string{"ordinary viewer chatter", "vip update", "slow mode enabled", "connection failed"} {
		if strings.Contains(chatRows, hidden) {
			t.Fatalf("mention-filtered chat still contains %q:\n%s", hidden, chatRows)
		}
	}

	updated, cmd = model.Update(tea.KeyPressMsg{Text: string([]rune{'1'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("mention filter toggle-off returned command %#v, want nil without asset services", cmd)
	}
	if model.activeChannelState().messageFilters.active() {
		t.Fatalf("filters after toggle-off = %q, want none", model.activeChannelState().messageFilters.summary())
	}
	if chatRows := ansi.Strip(strings.Join(model.chatRows(model.layout()), "\n")); !strings.Contains(chatRows, "ordinary viewer chatter") || !strings.Contains(chatRows, "hello @twi_bot") {
		t.Fatalf("unfiltered chat missing restored history:\n%s", chatRows)
	}
}

func TestMockShellComposerFocusedNumbersDoNotToggleMessageFilters(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.focus = focusComposer

	for _, r := range []rune{'1', '2', '3', '4', '0'} {
		updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated.(shellModel)
		if cmd != nil {
			t.Fatalf("composer numeric key %q returned command %#v, want nil", r, cmd)
		}
	}

	if got, want := model.activeChannelState().composer.text, "12340"; got != want {
		t.Fatalf("composer text after numeric input = %q, want %q", got, want)
	}
	if model.activeChannelState().messageFilters.active() {
		t.Fatalf("message filters after composer numeric input = %q, want none", model.activeChannelState().messageFilters.summary())
	}
}

func TestCommandPaletteTogglesAndResetsMessageFilters(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.activeChannelState().timeline.seedSettled(filterTestMessages("example"))
	model.activeChannelState().composer.text = "draft"
	model.activeChannelState().composer.replyTo = replyContextFromMessage(model.activeChannelState().timeline.messages[0])
	beforeReply := *model.activeChannelState().composer.replyTo

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune("roles"))})
	model = updated.(shellModel)
	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette role filter returned command %#v, want nil without asset services", cmd)
	}
	if !model.activeChannelState().messageFilters.enabled(messageFilterRoles) {
		t.Fatal("role filter is not active after palette command")
	}
	chatRows := ansi.Strip(strings.Join(model.chatRows(model.layout()), "\n"))
	if !strings.Contains(chatRows, "vip update") {
		t.Fatalf("role-filtered chat missing role message:\n%s", chatRows)
	}
	for _, hidden := range []string{"ordinary viewer chatter", "hello @twi_bot", "slow mode enabled", "connection failed"} {
		if strings.Contains(chatRows, hidden) {
			t.Fatalf("role-filtered chat still contains %q:\n%s", hidden, chatRows)
		}
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune("reset filters"))})
	model = updated.(shellModel)
	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("palette reset filters returned command %#v, want nil without asset services", cmd)
	}
	if model.activeChannelState().messageFilters.active() {
		t.Fatalf("filters after reset = %q, want none", model.activeChannelState().messageFilters.summary())
	}
	if got, want := model.activeChannelState().composer.text, "draft"; got != want {
		t.Fatalf("composer draft after reset = %q, want %q", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("reply selection after reset = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}
	chatRows = strings.Join(model.chatRows(model.layout()), "\n")
	for _, want := range []string{"ordinary viewer chatter", "vip update", "slow mode enabled", "connection failed"} {
		if !strings.Contains(chatRows, want) {
			t.Fatalf("reset chat missing %q:\n%s", want, chatRows)
		}
	}
}

func TestMessageFilterTogglesPreserveActiveSendQueueAndFeedback(t *testing.T) {
	client := livechattest.NewFake(2)
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.activeChannelState().timeline.seedSettled(filterTestMessages("example"))
	model.focus = focusComposer
	model.activeChannelState().composer.text = "first message"

	updated, firstCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if firstCmd == nil {
		t.Fatal("first Enter returned nil command, want active send command")
	}
	model.activeChannelState().composer.text = "second message"
	updated, secondCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if secondCmd != nil {
		t.Fatalf("second Enter returned command %#v while first send active, want queued only", secondCmd)
	}

	before := model.activeChannelState()
	if before.sending.active == nil || len(before.sending.queue) != 1 {
		t.Fatalf("send setup active=%#v queue=%#v, want one active and one queued", before.sending.active, before.sending.queue)
	}
	activeID := before.sending.active.ID
	activeText := before.sending.active.Text
	queuedID := before.sending.queue[0].ID
	queuedText := before.sending.queue[0].Text
	sendState := before.sending.state
	sendFeedback := before.sending.feedback

	model.focus = focusChat
	for _, r := range []rune{'1', '1'} {
		updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated.(shellModel)
		if cmd != nil {
			t.Fatalf("filter toggle %q returned command %#v without asset services, want nil", r, cmd)
		}
		after := model.activeChannelState()
		if after.sending.active == nil || after.sending.active.ID != activeID || after.sending.active.Text != activeText {
			t.Fatalf("activeSend after filter toggle %q = %#v, want id=%d text=%q", r, after.sending.active, activeID, activeText)
		}
		if len(after.sending.queue) != 1 || after.sending.queue[0].ID != queuedID || after.sending.queue[0].Text != queuedText {
			t.Fatalf("sendQueue after filter toggle %q = %#v, want id=%d text=%q", r, after.sending.queue, queuedID, queuedText)
		}
		if after.sending.state != sendState || after.sending.feedback != sendFeedback {
			t.Fatalf("send status after filter toggle %q = %q/%q, want %q/%q", r, after.sending.state, after.sending.feedback, sendState, sendFeedback)
		}
	}
}

func TestMessageFiltersArePerChannelAcrossSwitching(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "twi_bot"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newMockModel("alpha", cfg)
	alpha := model.channels.ensure("alpha")
	beta := model.channels.ensure("beta")
	alpha.timeline.seedSettled(filterTestMessages("alpha"))
	beta.timeline.seedSettled(filterTestMessages("beta"))
	beta.timeline.messages[0].Text = "beta ordinary chatter"
	beta.timeline.messages[1].Text = "beta hello @twi_bot"
	beta.timeline.messages[1].Fragments = []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@twi_bot"}}
	beta.timeline.messages[2].Text = "beta vip update"

	updated, _ := model.Update(tea.KeyPressMsg{Text: string([]rune{'1'})})
	model = updated.(shellModel)
	if !alpha.messageFilters.enabled(messageFilterMentions) {
		t.Fatal("alpha mention filter is not active")
	}
	if beta.messageFilters.active() {
		t.Fatalf("beta filters = %q, want none before switching", beta.messageFilters.summary())
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
	model = updated.(shellModel)
	if got, want := model.activeChannelName(), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if model.activeChannelState().messageFilters.active() {
		t.Fatalf("beta filters after switch = %q, want none", model.activeChannelState().messageFilters.summary())
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "beta ordinary chatter") || !strings.Contains(view, "beta vip update") {
		t.Fatalf("unfiltered beta view missing messages:\n%s", view)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{'2'})})
	model = updated.(shellModel)
	if !beta.messageFilters.enabled(messageFilterRoles) {
		t.Fatal("beta role filter is not active")
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "beta vip update") || strings.Contains(view, "beta ordinary chatter") {
		t.Fatalf("role-filtered beta view mismatch:\n%s", view)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{'['})})
	model = updated.(shellModel)
	if got, want := model.activeChannelName(), "alpha"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if !model.activeChannelState().messageFilters.enabled(messageFilterMentions) {
		t.Fatalf("alpha filters after return = %q, want mentions", model.activeChannelState().messageFilters.summary())
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "hello @twi_bot") || strings.Contains(view, "ordinary viewer chatter") {
		t.Fatalf("mention-filtered alpha view mismatch:\n%s", view)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{'0'})})
	model = updated.(shellModel)
	if model.activeChannelState().messageFilters.active() {
		t.Fatalf("alpha filters after reset = %q, want none", model.activeChannelState().messageFilters.summary())
	}
	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
	model = updated.(shellModel)
	if !model.activeChannelState().messageFilters.enabled(messageFilterRoles) {
		t.Fatalf("beta filters after alpha reset = %q, want roles still active", model.activeChannelState().messageFilters.summary())
	}
}

func TestMessageFiltersAllowKeyboardSelectionOfActiveReveal(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "twi_bot"
	model := newMockModel("example", cfg)
	state := model.activeChannelState()
	state.timeline.seedSettled([]twitch.ChatMessage{filterTestMessages("example")[0]})
	state.messageFilters.toggle(messageFilterMentions)

	revealing := filterTestMessages("example")[1]
	revealing.ID = "active-mention"
	if cmd := model.enqueueMessage(revealing); cmd == nil {
		t.Fatal("enqueueMessage returned nil, want scheduled reveal for active mention")
	}
	if len(state.timeline.activeMessages) == 0 {
		t.Fatal("active reveal message was not queued")
	}
	if rows := strings.Join(model.chatRows(model.layout()), "\n"); strings.Contains(rows, "ordinary viewer chatter") {
		t.Fatalf("filtered active reveal rows include hidden static message:\n%s", rows)
	}

	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{'r'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("reply shortcut returned command %#v, want nil", cmd)
	}
	if model.activeChannelState().composer.replyTo == nil || model.activeChannelState().composer.replyTo.MessageID != "active-mention" {
		t.Fatalf("replyTo after selecting active reveal = %#v, want active-mention", model.activeChannelState().composer.replyTo)
	}
	if got, want := model.focus, focusComposer; got != want {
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
			model := newMockModel("example", config.Default())
			model.activeChannelState().timeline.seedSettled(filterTestMessages("example"))
			model.activeChannelState().messageFilters.toggle(messageFilterMentions)

			updated, _ := model.Update(tea.WindowSizeMsg{Width: tt.width, Height: tt.height})
			view := ansi.Strip(updated.View().Content)

			assertViewFits(t, view, tt.width, tt.height)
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

// TestErrorFilterMatchesNoticeMsgIDRawTag is the filter half of livechat's
// TestMessageFromNoticeMatchesErrorFilterByRawTagAndLeavesIDEmpty: a notice
// keeps Twitch's msg-id only in RawTags, with no failure word in its text.
func TestErrorFilterMatchesNoticeMsgIDRawTag(t *testing.T) {
	message := twitch.ChatMessage{
		Type:    twitch.MessageTypeNotice,
		Text:    "Twitch notice",
		RawTags: map[string]string{"msg-id": "login_failed"},
	}
	if !messageMatchesFilter(message, messageFilterErrors, "") {
		t.Fatalf("notice did not match the error filter from its msg-id raw tag: %#v", message)
	}
}
