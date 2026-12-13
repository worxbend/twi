package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
)

func TestCompleteReconnectOutcomes(t *testing.T) {
	const unavailable = "manual reconnect unavailable for this chat source"
	for _, tt := range []struct {
		name       string
		previous   livechat.ConnectionStatus
		err        error
		wantStatus livechat.ConnectionStatus
		wantDetail string
	}{
		{"success", livechat.ConnectionConnected, nil, livechat.ConnectionConnecting, "manual reconnect started; waiting for Twitch IRC"},
		{"unavailable keeps the previous status", livechat.ConnectionConnected, livechat.ErrReconnectUnavailable, livechat.ConnectionConnected, unavailable},
		{"unavailable without a previous status", "", livechat.ErrReconnectUnavailable, livechat.ConnectionDisconnected, unavailable},
		{"already in progress", livechat.ConnectionConnected, livechat.ErrReconnectInProgress, livechat.ConnectionReconnecting, "manual reconnect already in progress"},
		{"canceled", livechat.ConnectionConnected, context.Canceled, livechat.ConnectionDisconnected, "manual reconnect canceled; retry with ctrl+r"},
		{
			"generic failure", livechat.ConnectionConnected, errors.New("dial tcp: connection refused"),
			livechat.ConnectionFailed, "manual reconnect failed: dial tcp: connection refused; retry with ctrl+r",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			h.channel("example").status = livechat.ConnectionState{Status: tt.previous, Detail: "previous detail"}

			h.send(reconnectCompletedMsg{channel: "example", err: tt.err})

			got := h.status()
			if got.Status != tt.wantStatus {
				t.Errorf("Status = %q, want %q", got.Status, tt.wantStatus)
			}
			if got.Detail != tt.wantDetail {
				t.Errorf("Detail = %q, want %q", got.Detail, tt.wantDetail)
			}
			if got.Channel != "example" {
				t.Errorf("Channel = %q, want %q", got.Channel, "example")
			}
			if !errors.Is(got.Err, tt.err) {
				t.Errorf("Err = %v, want %v", got.Err, tt.err)
			}
			if got.At.IsZero() {
				t.Error("At is zero, want the completion time")
			}
		})
	}
}

func seedReconnectScenario(t *testing.T) (*shellHarness, *livechattest.Fake, composerReplyContext) {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	client := livechattest.NewFake(1)
	if err := client.QueueReconnectError(errors.New("dial failed for oauth:secret-token")); err != nil {
		t.Fatalf("QueueReconnectError returned error: %v", err)
	}
	h := newLiveHarness(t, "alpha", cfg, client)
	alpha := h.channel("alpha")
	beta := h.channel("beta")

	alpha.timeline.seedSettled(numberedMockMessages("alpha", 3))
	alpha.composer.text = "alpha draft"
	alpha.composer.replyTo = replyContextFromMessage(alpha.timeline.messages[1])
	alpha.timeline.scrollOffset = 1
	beforeReply := *alpha.composer.replyTo
	beta.timeline.seedSettled(numberedMockMessages("beta", 2))
	beta.composer.text = "beta draft"
	beta.timeline.unread = 2
	return h, client, beforeReply
}

func TestReconnectPreservesChannelStateAndReportsFailureAndRepeatedRequests(t *testing.T) {
	h, client, beforeReply := seedReconnectScenario(t)

	cmd := startAndVerifyInFlightReconnect(t, h, client)
	h.send(cmd().(reconnectCompletedMsg))
	assertFailedReconnectRedacted(t, h)
	assertReconnectPreservedChannelState(t, h, beforeReply)

	cmd = h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("second ctrl+r returned nil command, want reconnect command")
	}
	h.send(cmd().(reconnectCompletedMsg))
	if got, want := client.ReconnectCount(), 2; got != want {
		t.Fatalf("reconnect count after retry = %d, want %d", got, want)
	}
	if got, want := h.channel("alpha").status.Status, livechat.ConnectionConnecting; got != want {
		t.Fatalf("status after successful reconnect = %q, want %q", got, want)
	}
	if !strings.Contains(h.channel("alpha").status.Detail, "waiting for Twitch IRC") {
		t.Fatalf("status detail after successful reconnect = %q, want waiting feedback", h.channel("alpha").status.Detail)
	}
	assertReconnectPreservedChannelState(t, h, beforeReply)
}

func startAndVerifyInFlightReconnect(t *testing.T, h *shellHarness, client *livechattest.Fake) tea.Cmd {
	t.Helper()
	cmd := h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("ctrl+r returned nil command, want reconnect command")
	}
	if !h.m.reconnectInFlight {
		t.Fatal("reconnectInFlight = false, want true")
	}
	if got, want := h.channel("alpha").status.Status, livechat.ConnectionReconnecting; got != want {
		t.Fatalf("status after first reconnect request = %q, want %q", got, want)
	}
	if repeatedCmd := h.press(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}); repeatedCmd != nil {
		t.Fatalf("repeated reconnect returned command %#v, want nil", repeatedCmd)
	}
	if !strings.Contains(h.channel("alpha").status.Detail, "already in progress") {
		t.Fatalf("repeated reconnect detail = %q, want in-progress feedback", h.channel("alpha").status.Detail)
	}
	if got, want := client.ReconnectCount(), 0; got != want {
		t.Fatalf("reconnect count before command executes = %d, want %d", got, want)
	}
	return cmd
}

func assertFailedReconnectRedacted(t *testing.T, h *shellHarness) {
	t.Helper()
	if h.m.reconnectInFlight {
		t.Fatal("reconnectInFlight after completion = true, want false")
	}
	if got, want := h.channel("alpha").status.Status, livechat.ConnectionFailed; got != want {
		t.Fatalf("status after failed reconnect = %q, want %q", got, want)
	}
	detail := h.channel("alpha").status.Detail
	if !strings.Contains(detail, "retry with ctrl+r") {
		t.Fatalf("failed reconnect detail = %q, want retry guidance", detail)
	}
	if strings.Contains(detail, "oauth:secret-token") {
		t.Fatalf("failed reconnect detail leaked token: %q", detail)
	}
}

func assertReconnectPreservedChannelState(t *testing.T, h *shellHarness, beforeReply composerReplyContext) {
	t.Helper()

	alpha := h.channel("alpha")
	beta := h.channel("beta")
	if alpha == nil || beta == nil {
		t.Fatalf("channel states = %#v, want alpha and beta", h.m.channels.channelNames())
	}
	if got, want := len(alpha.timeline.messages), 3; got != want {
		t.Fatalf("alpha history length = %d, want %d", got, want)
	}
	if got, want := len(beta.timeline.messages), 2; got != want {
		t.Fatalf("beta history length = %d, want %d", got, want)
	}
	if got, want := alpha.composer.text, "alpha draft"; got != want {
		t.Fatalf("alpha composerText = %q, want %q", got, want)
	}
	if alpha.composer.replyTo == nil || *alpha.composer.replyTo != beforeReply {
		t.Fatalf("alpha replyTo = %#v, want %#v", alpha.composer.replyTo, beforeReply)
	}
	if got, want := alpha.timeline.scrollOffset, 1; got != want {
		t.Fatalf("alpha scrollOffset = %d, want %d", got, want)
	}
	if got, want := beta.composer.text, "beta draft"; got != want {
		t.Fatalf("beta composerText = %q, want %q", got, want)
	}
	if got, want := beta.timeline.unread, 2; got != want {
		t.Fatalf("beta unread = %d, want %d", got, want)
	}
}
