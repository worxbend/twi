package app

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestQueueComposerSendBareMeKeepsDraftAndExplains(t *testing.T) {
	model := composerTestModel(t)
	activeChannelState(model).composer.text = "/me"

	updated, cmd := queueComposerSend(model)

	if cmd != nil {
		t.Fatal("bare /me started a send command; want feedback instead")
	}
	state := activeChannelState(updated)
	if state.composer.text != "/me" {
		t.Fatalf("composerText = %q, want the bare /me draft kept", state.composer.text)
	}
	if state.sending.state != composerSendFailed {
		t.Fatalf("sendState = %q, want %q", state.sending.state, composerSendFailed)
	}
	if state.sending.feedback != "usage: /me <action>" {
		t.Fatalf("sendFeedback = %q, want a usage hint", state.sending.feedback)
	}
}

func TestQueueComposerSendMeActionStillQueues(t *testing.T) {
	model := composerTestModel(t)
	model.services.client = livechattest.NewFake(1)
	activeChannelState(model).composer.text = "/me waves"

	updated, cmd := queueComposerSend(model)

	if cmd == nil {
		t.Fatal("no send command started for /me waves")
	}
	state := activeChannelState(updated)
	if state.composer.text != "" {
		t.Fatalf("composerText = %q, want cleared after queueing", state.composer.text)
	}
	if state.sending.active == nil || !state.sending.active.Action || state.sending.active.Text != "waves" {
		t.Fatalf("activeSend = %#v, want action send with text %q", state.sending.active, "waves")
	}
}
func TestFullSendQueueRetainsDraft(t *testing.T) {
	model := composerTestModel(t)
	model.services.client = livechattest.NewFake(1)
	state := activeChannelState(model)
	state.sending.queue = make([]queuedComposerSend, maxPendingComposerSends)
	state.composer.text = "keep this draft"
	updated, cmd := queueComposerSend(model)
	state = activeChannelState(updated)
	if cmd != nil || state.composer.text != "keep this draft" || len(state.sending.queue) != maxPendingComposerSends || state.sending.state != composerSendFailed {
		t.Fatal("queue pressure changed draft or scheduled work")
	}
}

// TestRestoreComposerTextJoinsFailedSends checks FEAT-030: failed sends come
// back as one joined draft capped at what Twitch takes, and the cap note joins
// the failure feedback instead of replacing it.
func TestRestoreComposerTextJoinsFailedSends(t *testing.T) {
	part := strings.Repeat("x", 300)
	state := &channelState{sending: sendPipeline{queue: []queuedComposerSend{{Text: part, Draft: part}}}}

	state.failWith(composerSendRateLimited, "rate limited", queuedComposerSend{Text: part, Draft: part})

	if got := utf8.RuneCountInString(state.composer.text); got != twitch.MaxChatMessageRunes {
		t.Fatalf("restored draft holds %d runes, want %d (FEAT-030)", got, twitch.MaxChatMessageRunes)
	}
	if want := "rate limited; " + draftCappedFeedback; state.sending.feedback != want {
		t.Fatalf("feedback = %q, want %q", state.sending.feedback, want)
	}
}

// TestRateLimitedSendFailureShowsRateLimited is the T-187 regression: the IRC
// client returns RateLimited together with an error, and the composer checked
// the error first, so a refused send read "failed" instead of "rate limited".
func TestRateLimitedSendFailureShowsRateLimited(t *testing.T) {
	client := livechattest.NewFake(1)
	detail := twitch.ErrSendQueueFull.Error()
	if err := client.QueueSendResult(livechat.SendResult{RateLimited: true, Detail: detail}, twitch.ErrSendQueueFull); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.channel("example").composer.text = "slow down?"

	h.run(h.press(tea.KeyPressMsg{Code: tea.KeyEnter}))

	if got, want := h.channel("example").sending.state, composerSendRateLimited; got != want {
		t.Fatalf("sendState = %q, want %q", got, want)
	}
	if got := h.composer(); got != "slow down?" {
		t.Fatalf("composer = %q, want the draft restored for a retry", got)
	}
	if want := "rate limited: " + detail; h.channel("example").sending.feedback != want {
		t.Fatalf("sendFeedback = %q, want %q", h.channel("example").sending.feedback, want)
	}
}

func TestLiveShellEnterQueuesComposerSendAndSuccessKeepsComposerCleared(t *testing.T) {
	client := livechattest.NewFake(1)
	acceptedAt := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	if err := client.QueueSendResult(livechat.SendResult{MessageID: "sent-1", AcceptedAt: acceptedAt, Detail: "accepted by Twitch"}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	cfg := config.Default()
	cfg.Twitch.Username = "self_user"
	h := newLiveHarness(t, "example", cfg, client)
	h.m.focus = focusComposer
	h.channel("example").composer.text = " hello chat "

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter returned nil command, want send command")
	}
	if got := h.composer(); got != "" {
		t.Fatalf("composerText after queue = %q, want cleared", got)
	}
	if send := h.channel("example").sending.active; send == nil || send.Channel != "example" || send.Text != "hello chat" {
		t.Fatalf("activeSend = %#v, want queued trimmed send for #example", send)
	}
	if got, want := h.channel("example").sending.state, composerSendSending; got != want {
		t.Fatalf("sendState after queue = %q, want %q", got, want)
	}

	sendMsg := cmd()
	completed, ok := sendMsg.(composerSendCompletedMsg)
	if !ok {
		t.Fatalf("send command returned %T, want composerSendCompletedMsg", sendMsg)
	}
	if extra := h.send(completed); extra != nil {
		t.Fatalf("successful single send returned extra command %#v", extra)
	}
	if got := h.composer(); got != "" {
		t.Fatalf("composerText after success = %q, want cleared", got)
	}
	if got, want := h.channel("example").sending.state, composerSendSucceeded; got != want {
		t.Fatalf("sendState after success = %q, want %q", got, want)
	}
	messages := h.messages()
	if len(messages) != 1 {
		t.Fatalf("messages after success = %d, want local sent message: %#v", len(messages), messages)
	}
	local := messages[0]
	if local.ID != "sent-1" || local.Channel != "example" || local.Text != "hello chat" || local.DisplayName != "self_user" || local.Type != twitch.MessageTypeChat {
		t.Fatalf("local sent message = %#v, want self-authored chat row", local)
	}
	if !local.Timestamp.Equal(acceptedAt) {
		t.Fatalf("local sent timestamp = %v, want %v", local.Timestamp, acceptedAt)
	}
	sent := client.SentRequests()
	if len(sent) != 1 || sent[0].Channel != "example" || sent[0].Text != "hello chat" {
		t.Fatalf("SentRequests = %#v, want one trimmed send to active channel", sent)
	}
	view := h.view()
	for _, want := range []string{"accepted by Twitch", "hello chat", "self_user"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q after successful send:\n%s", want, view)
		}
	}
}

func TestLiveShellIncomingEchoReplacesLocalSentMessage(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Twitch.Username = "self_user"
	client := livechattest.NewFake(1)
	acceptedAt := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	if err := client.QueueSendResult(livechat.SendResult{MessageID: "sent-echo", AcceptedAt: acceptedAt}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", cfg, client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "hello chat"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	updated, _ = model.Update(cmd().(composerSendCompletedMsg))
	model = updated.(shellModel)
	if got := len(activeChannelState(model).timeline.messages); got != 1 {
		t.Fatalf("messages after local echo = %d, want 1", got)
	}

	serverEcho := twitch.ChatMessage{
		ID:          "sent-echo",
		Channel:     "example",
		Timestamp:   acceptedAt.Add(time.Second),
		AuthorLogin: "self_user",
		DisplayName: "Self User",
		Text:        "hello chat from Twitch",
		Type:        twitch.MessageTypeChat,
	}
	updated, _ = model.Update(chatClientMessageMsg{message: serverEcho, ok: true})
	model = updated.(shellModel)

	messages := activeChannelState(model).timeline.messages
	if len(messages) != 1 {
		t.Fatalf("messages after server echo = %d, want replacement only: %#v", len(messages), messages)
	}
	if messages[0].ID != "sent-echo" || messages[0].Text != "hello chat from Twitch" || messages[0].DisplayName != "Self User" {
		t.Fatalf("message after server echo = %#v, want authoritative Twitch row", messages[0])
	}
}

func TestLiveShellEnterIgnoresEmptyComposer(t *testing.T) {
	client := livechattest.NewFake(1)
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "   "

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("empty composer returned command %#v, want nil", cmd)
	}
	if activeChannelState(model).sending.active != nil || len(activeChannelState(model).sending.queue) != 0 {
		t.Fatalf("empty composer queued send: active=%#v queue=%#v", activeChannelState(model).sending.active, activeChannelState(model).sending.queue)
	}
	if got := client.SentRequests(); len(got) != 0 {
		t.Fatalf("SentRequests length = %d, want 0", len(got))
	}
}

func TestLiveShellFailedSendShowsReasonAndRestoresComposer(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "please send"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

	if got, want := activeChannelState(model).composer.text, "please send"; got != want {
		t.Fatalf("composerText after failed send = %q, want %q", got, want)
	}
	if got, want := activeChannelState(model).sending.state, composerSendFailed; got != want {
		t.Fatalf("sendState after failure = %q, want %q", got, want)
	}
	for _, want := range []string{"failed", errNetworkUnavailable.Error()} {
		if !strings.Contains(ansi.Strip(model.View().Content), want) {
			t.Fatalf("view missing %q after failed send:\n%s", want, ansi.Strip(model.View().Content))
		}
	}
}

func TestLiveShellSendFailureUsesSendScopeGuidance(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{}, errors.Join(twitch.ErrAuthFailed, errors.New("missing scope for oauth:secret-token"))); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "please send"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

	if strings.Contains(activeChannelState(model).sending.feedback, "oauth:secret-token") {
		t.Fatalf("sendFeedback leaked token: %q", activeChannelState(model).sending.feedback)
	}
	for _, want := range []string{"chat:edit", "send failed"} {
		if !strings.Contains(activeChannelState(model).sending.feedback, want) {
			t.Fatalf("sendFeedback = %q, want %q", activeChannelState(model).sending.feedback, want)
		}
	}
	if strings.Contains(activeChannelState(model).sending.feedback, "chat:read") {
		t.Fatalf("sendFeedback points at read scope instead of edit scope: %q", activeChannelState(model).sending.feedback)
	}
}

func TestLiveShellFailedSendRestoresQueuedFollowupText(t *testing.T) {
	client := livechattest.NewFake(2)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "first message"

	updated, firstCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if firstCmd == nil {
		t.Fatal("first Enter returned nil command, want send command")
	}
	activeChannelState(model).composer.text = "second message"
	updated, secondCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if secondCmd != nil {
		t.Fatalf("queued follow-up returned command %#v while first send active, want nil", secondCmd)
	}
	if got := activeChannelState(model).composer.text; got != "" {
		t.Fatalf("composerText after queued follow-up = %q, want cleared", got)
	}
	if got := len(activeChannelState(model).sending.queue); got != 1 {
		t.Fatalf("sendQueue length = %d, want 1 queued follow-up", got)
	}

	completed := firstCmd().(composerSendCompletedMsg)
	updated, cmd := model.Update(completed)
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("failed send returned next queued command %#v, want queue stopped", cmd)
	}
	if got := len(activeChannelState(model).sending.queue); got != 0 {
		t.Fatalf("sendQueue length after failure = %d, want drained into composer", got)
	}
	for _, want := range []string{"first message", "second message"} {
		if !strings.Contains(activeChannelState(model).composer.text, want) {
			t.Fatalf("composerText after failed queued send = %q, want it to contain %q", activeChannelState(model).composer.text, want)
		}
	}
	if got := len(client.SentRequests()); got != 1 {
		t.Fatalf("SentRequests length = %d, want only first send attempted", got)
	}
	for _, want := range []string{"failed", errNetworkUnavailable.Error()} {
		if !strings.Contains(ansi.Strip(model.View().Content), want) {
			t.Fatalf("view missing %q after queued failure:\n%s", want, ansi.Strip(model.View().Content))
		}
	}
}

func TestLiveShellRateLimitedSendShowsReasonAndRestoresComposer(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{
		RateLimited: true,
		RetryAfter:  30 * time.Second,
		Detail:      "sending messages too quickly",
	}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "slow down?"

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

	if got, want := activeChannelState(model).composer.text, "slow down?"; got != want {
		t.Fatalf("composerText after rate limit = %q, want %q", got, want)
	}
	if got, want := activeChannelState(model).sending.state, composerSendRateLimited; got != want {
		t.Fatalf("sendState after rate limit = %q, want %q", got, want)
	}
	for _, want := range []string{"rate limited", "sending messages too quickly"} {
		if !strings.Contains(ansi.Strip(model.View().Content), want) {
			t.Fatalf("view missing %q after rate limit:\n%s", want, ansi.Strip(model.View().Content))
		}
	}
}

func perChannelSendFixture(t *testing.T) (shellModel, *livechattest.Fake) {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	client := livechattest.NewFake(3)
	for _, queued := range []struct {
		result livechat.SendResult
		err    error
	}{
		{result: livechat.SendResult{AcceptedAt: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC), Detail: "beta action accepted"}},
		{result: livechat.SendResult{RateLimited: true, RetryAfter: 10 * time.Second, Detail: "alpha cooldown"}},
		{err: errNetworkUnavailable},
	} {
		if err := client.QueueSendResult(queued.result, queued.err); err != nil {
			t.Fatalf("QueueSendResult returned error: %v", err)
		}
	}
	model := newLiveModelWithClock("alpha", cfg, client, nil)
	model.channels.ensure("alpha").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "alpha-parent", Channel: "alpha", Timestamp: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC), DisplayName: "alpha_viewer", Text: "alpha question", Type: twitch.MessageTypeChat},
	})
	model.channels.ensure("beta").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "beta-parent", Channel: "beta", Timestamp: time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC), DisplayName: "beta_viewer", Text: "beta question", Type: twitch.MessageTypeChat},
	})
	return model, client
}

func TestLiveShellKeepsComposerSendStatePerChannel(t *testing.T) {
	model, client := perChannelSendFixture(t)
	alpha := model.channels.ensure("alpha")
	beta := model.channels.ensure("beta")
	alpha.composer.text = "alpha draft"

	t.Run("alpha reply selection", func(t *testing.T) {
		updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
		model = updated.(shellModel)
		if cmd != nil {
			t.Fatalf("alpha reply selection returned command %#v, want nil", cmd)
		}
		if alpha.composer.replyTo == nil || alpha.composer.replyTo.MessageID != "alpha-parent" {
			t.Fatalf("alpha replyTo = %#v, want alpha-parent", alpha.composer.replyTo)
		}
	})

	t.Run("switch to beta keeps drafts", func(t *testing.T) {
		updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
		model = updated.(shellModel)
		if cmd != nil {
			t.Fatalf("switch to beta returned command %#v, want nil", cmd)
		}
		if got, want := activeChannelName(model), "beta"; got != want {
			t.Fatalf("active channel = %q, want %q", got, want)
		}
		if got, want := alpha.composer.text, "alpha draft"; got != want {
			t.Fatalf("alpha draft after switching = %q, want %q", got, want)
		}
		if got := beta.composer.text; got != "" {
			t.Fatalf("beta draft after switching = %q, want empty", got)
		}
	})

	t.Run("beta action succeeds off-channel", func(t *testing.T) {
		updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
		model = updated.(shellModel)
		if beta.composer.replyTo == nil || beta.composer.replyTo.MessageID != "beta-parent" {
			t.Fatalf("beta replyTo = %#v, want beta-parent", beta.composer.replyTo)
		}
		model.focus = focusComposer
		beta.composer.text = " /me beta waves "
		updated, betaActionCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		model = updated.(shellModel)
		if betaActionCmd == nil {
			t.Fatal("beta /me Enter returned nil command, want send command")
		}
		if beta.composer.replyTo != nil || beta.composer.text != "" {
			t.Fatalf("beta composer after queue = text %q reply %#v, want cleared", beta.composer.text, beta.composer.replyTo)
		}

		model.focus = focusChat
		updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{'['})})
		model = updated.(shellModel)
		if got, want := activeChannelName(model), "alpha"; got != want {
			t.Fatalf("active channel = %q, want %q", got, want)
		}
		if alpha.composer.replyTo == nil || alpha.composer.replyTo.MessageID != "alpha-parent" || alpha.composer.text != "alpha draft" {
			t.Fatalf("alpha state after beta queue = text %q reply %#v, want preserved", alpha.composer.text, alpha.composer.replyTo)
		}
		updated, _ = model.Update(betaActionCmd().(composerSendCompletedMsg))
		model = updated.(shellModel)
		if got, want := alpha.composer.text, "alpha draft"; got != want {
			t.Fatalf("alpha draft after off-channel beta completion = %q, want %q", got, want)
		}
		if got, want := beta.sending.state, composerSendSucceeded; got != want {
			t.Fatalf("beta sendState after action success = %q, want %q", got, want)
		}
	})

	t.Run("alpha reply rate-limited keeps draft and reply", func(t *testing.T) {
		model.focus = focusComposer
		alpha.composer.text = "alpha reply body"
		updated, alphaRateLimitCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		model = updated.(shellModel)
		if alphaRateLimitCmd == nil {
			t.Fatal("alpha reply Enter returned nil command, want send command")
		}
		updated, _ = model.Update(alphaRateLimitCmd().(composerSendCompletedMsg))
		model = updated.(shellModel)
		if got, want := alpha.composer.text, "alpha reply body"; got != want {
			t.Fatalf("alpha draft after rate limit = %q, want %q", got, want)
		}
		if alpha.composer.replyTo == nil || alpha.composer.replyTo.MessageID != "alpha-parent" {
			t.Fatalf("alpha replyTo after rate limit = %#v, want alpha-parent", alpha.composer.replyTo)
		}
		if got, want := alpha.sending.state, composerSendRateLimited; got != want {
			t.Fatalf("alpha sendState after rate limit = %q, want %q", got, want)
		}
		if !strings.Contains(alpha.sending.feedback, "alpha cooldown") {
			t.Fatalf("alpha sendFeedback = %q, want rate-limit detail", alpha.sending.feedback)
		}
	})

	t.Run("beta view hides alpha rate limit", func(t *testing.T) {
		model.focus = focusChat
		updated, _ := model.Update(tea.KeyPressMsg{Text: string([]rune{']'})})
		model = updated.(shellModel)
		if got, want := activeChannelName(model), "beta"; got != want {
			t.Fatalf("active channel = %q, want %q", got, want)
		}
		if strings.Contains(ansi.Strip(model.View().Content), "alpha cooldown") {
			t.Fatalf("beta view leaked alpha rate-limit feedback:\n%s", ansi.Strip(model.View().Content))
		}
	})

	t.Run("beta failure restores only beta draft", func(t *testing.T) {
		model.focus = focusComposer
		beta.composer.text = "beta failed send"
		updated, betaFailureCmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		model = updated.(shellModel)
		if betaFailureCmd == nil {
			t.Fatal("beta failed-send Enter returned nil command, want send command")
		}

		model.focus = focusChat
		updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune{'['})})
		model = updated.(shellModel)
		alpha.composer.text = "alpha fresh draft"
		updated, _ = model.Update(betaFailureCmd().(composerSendCompletedMsg))
		model = updated.(shellModel)
		if got, want := beta.composer.text, "beta failed send"; got != want {
			t.Fatalf("beta draft after off-channel failure = %q, want %q", got, want)
		}
		if got, want := alpha.composer.text, "alpha fresh draft"; got != want {
			t.Fatalf("alpha draft after off-channel beta failure = %q, want %q", got, want)
		}
		if got, want := beta.sending.state, composerSendFailed; got != want {
			t.Fatalf("beta sendState after failure = %q, want %q", got, want)
		}
		if !strings.Contains(beta.sending.feedback, errNetworkUnavailable.Error()) {
			t.Fatalf("beta sendFeedback = %q, want failure detail", beta.sending.feedback)
		}
	})

	t.Run("sends are ordered", func(t *testing.T) {
		sent := client.SentRequests()
		if got, want := len(sent), 3; got != want {
			t.Fatalf("SentRequests length = %d, want %d: %#v", got, want, sent)
		}
		if sent[0].Channel != "beta" || !sent[0].Action || sent[0].Text != "beta waves" {
			t.Fatalf("first send = %#v, want beta /me action", sent[0])
		}
		if sent[1].Channel != "alpha" || sent[1].ReplyToMessageID != "alpha-parent" || sent[1].Text != "alpha reply body" {
			t.Fatalf("second send = %#v, want alpha reply", sent[1])
		}
		if sent[2].Channel != "beta" || sent[2].Text != "beta failed send" {
			t.Fatalf("third send = %#v, want beta failed send", sent[2])
		}
	})
}

func TestLiveShellMeInputQueuesActionSend(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{AcceptedAt: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	model := newLiveModelWithClock("example", config.Default(), client, nil)
	model.focus = focusComposer
	activeChannelState(model).composer.text = " /me waves at chat "

	updated, cmd := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if cmd == nil {
		t.Fatal("/me Enter returned nil command, want send command")
	}
	completed := cmd().(composerSendCompletedMsg)
	updated, _ = model.Update(completed)
	model = updated.(shellModel)

	sent := client.SentRequests()
	if len(sent) != 1 {
		t.Fatalf("SentRequests length = %d, want 1", len(sent))
	}
	if got, want := sent[0].Text, "waves at chat"; got != want {
		t.Fatalf("Text = %q, want stripped action body %q", got, want)
	}
	if !sent[0].Action {
		t.Fatal("Action = false, want true")
	}
	messages := activeChannelState(model).timeline.messages
	if len(messages) != 1 {
		t.Fatalf("messages after action send = %d, want local action row: %#v", len(messages), messages)
	}
	if messages[0].Text != "waves at chat" || messages[0].Type != twitch.MessageTypeAction {
		t.Fatalf("local action message = %#v, want action row", messages[0])
	}
}
