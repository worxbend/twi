package app

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestQueueComposerSendBareMeKeepsDraftAndExplains(t *testing.T) {
	h := &shellHarness{t: t, m: composerTestModel(t)}
	h.setComposer("/me")

	cmd := queueComposerSend(&h.m)

	if cmd != nil {
		t.Fatal("bare /me started a send command; want feedback instead")
	}
	if h.composer() != "/me" {
		t.Fatalf("composerText = %q, want the bare /me draft kept", h.composer())
	}
	if h.sending().state != composerSendFailed {
		t.Fatalf("sendState = %q, want %q", h.sending().state, composerSendFailed)
	}
	if h.sending().feedback != "usage: /me <action>" {
		t.Fatalf("sendFeedback = %q, want a usage hint", h.sending().feedback)
	}
}

func TestQueueComposerSendMeActionStillQueues(t *testing.T) {
	h := &shellHarness{t: t, m: composerTestModel(t)}
	h.m.services.client = livechattest.NewFake(1)
	h.setComposer("/me waves")

	cmd := queueComposerSend(&h.m)

	if cmd == nil {
		t.Fatal("no send command started for /me waves")
	}
	if h.composer() != "" {
		t.Fatalf("composerText = %q, want cleared after queueing", h.composer())
	}
	if active := h.sending().active; active == nil || !active.Action || active.Text != "waves" {
		t.Fatalf("activeSend = %#v, want action send with text %q", active, "waves")
	}
}

func TestFullSendQueueRetainsDraft(t *testing.T) {
	h := &shellHarness{t: t, m: composerTestModel(t)}
	h.m.services.client = livechattest.NewFake(1)
	h.sending().queue = make([]queuedComposerSend, maxPendingComposerSends)
	h.setComposer("keep this draft")
	cmd := queueComposerSend(&h.m)
	if cmd != nil || h.composer() != "keep this draft" || len(h.sending().queue) != maxPendingComposerSends || h.sending().state != composerSendFailed {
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
	h.setComposer(" hello chat ")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("Enter returned nil command, want send command")
	}
	if got := h.composer(); got != "" {
		t.Fatalf("composerText after queue = %q, want cleared", got)
	}
	if send := h.sending().active; send == nil || send.Channel != "example" || send.Text != "hello chat" {
		t.Fatalf("activeSend = %#v, want queued trimmed send for #example", send)
	}
	if got, want := h.sending().state, composerSendSending; got != want {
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
	if got, want := h.sending().state, composerSendSucceeded; got != want {
		t.Fatalf("sendState after success = %q, want %q", got, want)
	}
	messages := h.messages()
	if len(messages) != 1 {
		t.Fatalf("messages after success = %d, want local sent message: %#v", len(messages), messages)
	}
	if local := messages[0]; local.ID != "sent-1" || local.Channel != "example" || local.Text != "hello chat" || local.DisplayName != "self_user" || local.Type != twitch.MessageTypeChat || !local.Timestamp.Equal(acceptedAt) {
		t.Fatalf("local sent message = %#v, want self-authored chat row at %v", local, acceptedAt)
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
	h := newLiveHarness(t, "example", cfg, client)
	h.m.focus = focusComposer
	h.setComposer("hello chat")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.send(cmd().(composerSendCompletedMsg))
	if got := len(h.messages()); got != 1 {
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
	h.send(chatClientMessageMsg{message: serverEcho, ok: true})

	messages := h.messages()
	if len(messages) != 1 {
		t.Fatalf("messages after server echo = %d, want replacement only: %#v", len(messages), messages)
	}
	if messages[0].ID != "sent-echo" || messages[0].Text != "hello chat from Twitch" || messages[0].DisplayName != "Self User" {
		t.Fatalf("message after server echo = %#v, want authoritative Twitch row", messages[0])
	}
}

func TestLiveShellEnterIgnoresEmptyComposer(t *testing.T) {
	client := livechattest.NewFake(1)
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setComposer("   ")

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatalf("empty composer returned command %#v, want nil", cmd)
	}
	if h.sending().active != nil || len(h.sending().queue) != 0 {
		t.Fatalf("empty composer queued send: active=%#v queue=%#v", h.sending().active, h.sending().queue)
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
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setComposer("please send")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.send(cmd().(composerSendCompletedMsg))

	if got, want := h.composer(), "please send"; got != want {
		t.Fatalf("composerText after failed send = %q, want %q", got, want)
	}
	if got, want := h.sending().state, composerSendFailed; got != want {
		t.Fatalf("sendState after failure = %q, want %q", got, want)
	}
	for _, want := range []string{"failed", errNetworkUnavailable.Error()} {
		if !strings.Contains(h.view(), want) {
			t.Fatalf("view missing %q after failed send:\n%s", want, h.view())
		}
	}
}

func TestLiveShellSendFailureUsesSendScopeGuidance(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{}, errors.Join(twitch.ErrAuthFailed, errors.New("missing scope for oauth:secret-token"))); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setComposer("please send")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.send(cmd().(composerSendCompletedMsg))

	if strings.Contains(h.sending().feedback, "oauth:secret-token") {
		t.Fatalf("sendFeedback leaked token: %q", h.sending().feedback)
	}
	for _, want := range []string{"chat:edit", "send failed"} {
		if !strings.Contains(h.sending().feedback, want) {
			t.Fatalf("sendFeedback = %q, want %q", h.sending().feedback, want)
		}
	}
	if strings.Contains(h.sending().feedback, "chat:read") {
		t.Fatalf("sendFeedback points at read scope instead of edit scope: %q", h.sending().feedback)
	}
}

func TestLiveShellFailedSendRestoresQueuedFollowupText(t *testing.T) {
	client := livechattest.NewFake(2)
	if err := client.QueueSendResult(livechat.SendResult{}, errNetworkUnavailable); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setComposer("first message")

	firstCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if firstCmd == nil {
		t.Fatal("first Enter returned nil command, want send command")
	}
	h.setComposer("second message")
	if secondCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter}); secondCmd != nil {
		t.Fatalf("queued follow-up returned command %#v while first send active, want nil", secondCmd)
	}
	if got := h.composer(); got != "" {
		t.Fatalf("composerText after queued follow-up = %q, want cleared", got)
	}
	if got := len(h.sending().queue); got != 1 {
		t.Fatalf("sendQueue length = %d, want 1 queued follow-up", got)
	}

	if cmd := h.send(firstCmd().(composerSendCompletedMsg)); cmd != nil {
		t.Fatalf("failed send returned next queued command %#v, want queue stopped", cmd)
	}
	if got := len(h.sending().queue); got != 0 {
		t.Fatalf("sendQueue length after failure = %d, want drained into composer", got)
	}
	for _, want := range []string{"first message", "second message"} {
		if !strings.Contains(h.composer(), want) {
			t.Fatalf("composerText after failed queued send = %q, want it to contain %q", h.composer(), want)
		}
	}
	if got := len(client.SentRequests()); got != 1 {
		t.Fatalf("SentRequests length = %d, want only first send attempted", got)
	}
	for _, want := range []string{"failed", errNetworkUnavailable.Error()} {
		if !strings.Contains(h.view(), want) {
			t.Fatalf("view missing %q after queued failure:\n%s", want, h.view())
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
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setComposer("slow down?")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	h.send(cmd().(composerSendCompletedMsg))

	if got, want := h.composer(), "slow down?"; got != want {
		t.Fatalf("composerText after rate limit = %q, want %q", got, want)
	}
	if got, want := h.sending().state, composerSendRateLimited; got != want {
		t.Fatalf("sendState after rate limit = %q, want %q", got, want)
	}
	for _, want := range []string{"rate limited", "sending messages too quickly"} {
		if !strings.Contains(h.view(), want) {
			t.Fatalf("view missing %q after rate limit:\n%s", want, h.view())
		}
	}
}

func perChannelSendFixture(t *testing.T) (*shellHarness, *livechattest.Fake) {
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
	h := newLiveHarness(t, "alpha", cfg, client)
	h.m.channels.ensure("alpha").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "alpha-parent", Channel: "alpha", Timestamp: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC), DisplayName: "alpha_viewer", Text: "alpha question", Type: twitch.MessageTypeChat},
	})
	h.m.channels.ensure("beta").timeline.seedSettled([]twitch.ChatMessage{
		{ID: "beta-parent", Channel: "beta", Timestamp: time.Date(2026, 7, 2, 12, 0, 1, 0, time.UTC), DisplayName: "beta_viewer", Text: "beta question", Type: twitch.MessageTypeChat},
	})
	return h, client
}

func TestLiveShellKeepsComposerSendStatePerChannel(t *testing.T) {
	h, client := perChannelSendFixture(t)
	h.channel("alpha").composer.text = "alpha draft"

	t.Run("alpha reply selection", func(t *testing.T) {
		if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyUp}); cmd != nil {
			t.Fatalf("alpha reply selection returned command %#v, want nil", cmd)
		}
		if reply := h.channel("alpha").composer.replyTo; reply == nil || reply.MessageID != "alpha-parent" {
			t.Fatalf("alpha replyTo = %#v, want alpha-parent", reply)
		}
	})
	t.Run("switch to beta keeps drafts", func(t *testing.T) {
		assertPerChannelSwitchToBeta(t, h)
	})
	t.Run("beta action succeeds off-channel", func(t *testing.T) {
		assertPerChannelBetaActionOffChannel(t, h)
	})
	t.Run("alpha reply rate-limited keeps draft and reply", func(t *testing.T) {
		assertPerChannelAlphaRateLimited(t, h)
	})
	t.Run("beta view hides alpha rate limit", func(t *testing.T) {
		h.m.focus = focusChat
		h.typeText("]")
		if got, want := activeChannelName(h.m), "beta"; got != want {
			t.Fatalf("active channel = %q, want %q", got, want)
		}
		if strings.Contains(h.view(), "alpha cooldown") {
			t.Fatalf("beta view leaked alpha rate-limit feedback:\n%s", h.view())
		}
	})
	t.Run("beta failure restores only beta draft", func(t *testing.T) {
		assertPerChannelBetaFailureOffChannel(t, h)
	})
	t.Run("sends are ordered", func(t *testing.T) {
		assertPerChannelSentOrder(t, client)
	})
}

func assertPerChannelSwitchToBeta(t *testing.T, h *shellHarness) {
	t.Helper()
	if cmd := h.typeText("]"); cmd != nil {
		t.Fatalf("switch to beta returned command %#v, want nil", cmd)
	}
	if got, want := activeChannelName(h.m), "beta"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if got, want := h.channel("alpha").composer.text, "alpha draft"; got != want {
		t.Fatalf("alpha draft after switching = %q, want %q", got, want)
	}
	if got := h.channel("beta").composer.text; got != "" {
		t.Fatalf("beta draft after switching = %q, want empty", got)
	}
}

func assertPerChannelBetaActionOffChannel(t *testing.T, h *shellHarness) {
	t.Helper()
	alpha, beta := h.channel("alpha"), h.channel("beta")
	h.press(tea.KeyPressMsg{Code: tea.KeyUp})
	if beta.composer.replyTo == nil || beta.composer.replyTo.MessageID != "beta-parent" {
		t.Fatalf("beta replyTo = %#v, want beta-parent", beta.composer.replyTo)
	}
	h.m.focus = focusComposer
	beta.composer.text = " /me beta waves "
	betaActionCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if betaActionCmd == nil {
		t.Fatal("beta /me Enter returned nil command, want send command")
	}
	if beta.composer.replyTo != nil || beta.composer.text != "" {
		t.Fatalf("beta composer after queue = text %q reply %#v, want cleared", beta.composer.text, beta.composer.replyTo)
	}

	h.m.focus = focusChat
	h.typeText("[")
	if got, want := activeChannelName(h.m), "alpha"; got != want {
		t.Fatalf("active channel = %q, want %q", got, want)
	}
	if alpha.composer.replyTo == nil || alpha.composer.replyTo.MessageID != "alpha-parent" || alpha.composer.text != "alpha draft" {
		t.Fatalf("alpha state after beta queue = text %q reply %#v, want preserved", alpha.composer.text, alpha.composer.replyTo)
	}
	h.send(betaActionCmd().(composerSendCompletedMsg))
	if got, want := alpha.composer.text, "alpha draft"; got != want {
		t.Fatalf("alpha draft after off-channel beta completion = %q, want %q", got, want)
	}
	if got, want := beta.sending.state, composerSendSucceeded; got != want {
		t.Fatalf("beta sendState after action success = %q, want %q", got, want)
	}
}

func assertPerChannelAlphaRateLimited(t *testing.T, h *shellHarness) {
	t.Helper()
	alpha := h.channel("alpha")
	h.m.focus = focusComposer
	alpha.composer.text = "alpha reply body"
	alphaRateLimitCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if alphaRateLimitCmd == nil {
		t.Fatal("alpha reply Enter returned nil command, want send command")
	}
	h.send(alphaRateLimitCmd().(composerSendCompletedMsg))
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
}

func assertPerChannelBetaFailureOffChannel(t *testing.T, h *shellHarness) {
	t.Helper()
	alpha, beta := h.channel("alpha"), h.channel("beta")
	h.m.focus = focusComposer
	beta.composer.text = "beta failed send"
	betaFailureCmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if betaFailureCmd == nil {
		t.Fatal("beta failed-send Enter returned nil command, want send command")
	}

	h.m.focus = focusChat
	h.typeText("[")
	alpha.composer.text = "alpha fresh draft"
	h.send(betaFailureCmd().(composerSendCompletedMsg))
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
}

func assertPerChannelSentOrder(t *testing.T, client *livechattest.Fake) {
	t.Helper()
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
}

func TestLiveShellMeInputQueuesActionSend(t *testing.T) {
	client := livechattest.NewFake(1)
	if err := client.QueueSendResult(livechat.SendResult{AcceptedAt: time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)}, nil); err != nil {
		t.Fatalf("QueueSendResult returned error: %v", err)
	}
	h := newLiveHarness(t, "example", config.Default(), client)
	h.m.focus = focusComposer
	h.setComposer(" /me waves at chat ")

	cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("/me Enter returned nil command, want send command")
	}
	h.send(cmd().(composerSendCompletedMsg))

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
	messages := h.messages()
	if len(messages) != 1 {
		t.Fatalf("messages after action send = %d, want local action row: %#v", len(messages), messages)
	}
	if messages[0].Text != "waves at chat" || messages[0].Type != twitch.MessageTypeAction {
		t.Fatalf("local action message = %#v, want action row", messages[0])
	}
}
