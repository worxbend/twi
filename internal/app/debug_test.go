package app

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

func TestAppDebugLogsSanitizeConnectionStateAndSendResult(t *testing.T) {
	var logs bytes.Buffer
	logger := debuglog.New(&logs, debuglog.Options{
		Enabled: true,
		Secrets: []secret.Secret{
			secret.NewSecret("explicit-send-secret"),
		},
	})
	model := newLiveModelWithClockAndOptions("example", config.Default(), livechattest.NewFake(1), nil, ClientOptions{DebugLogger: logger})

	state := livechat.ConnectionState{
		Status:  livechat.ConnectionFailed,
		Channel: "example",
		Detail:  "failed with oauth:state-secret",
		Err:     errors.New("connection failed client_secret=connection-secret"),
		At:      time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC),
	}
	updated, _ := model.Update(chatClientConnectionStateMsg{state: state, ok: true})
	model = updated.(shellModel)
	activeChannelState(model).sending.active = &queuedComposerSend{
		ID:      1,
		Channel: "example",
		Text:    "hello oauth:text-secret",
		Draft:   "hello oauth:draft-secret",
	}
	onComposerSendCompleted(&model, composerSendCompletedMsg{
		id:     1,
		result: livechat.SendResult{MessageID: "message-1", Detail: "accepted access_token=result-secret"},
		err:    errors.New("send failed refresh_token=explicit-send-secret"),
	})

	output := logs.String()
	for _, want := range []string{`"event":"app.connection_state.received"`, `"status":"failed"`, `"event":"app.send.complete"`, `"message_id":"message-1"`, `"text_length":`} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
	for _, forbidden := range []string{
		"oauth:state-secret",
		"state-secret",
		"connection-secret",
		"oauth:text-secret",
		"text-secret",
		"oauth:draft-secret",
		"draft-secret",
		"result-secret",
		"explicit-send-secret",
		"ConnectionState",
		"SendResult",
	} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("debug log leaked %q:\n%s", forbidden, output)
		}
	}
}

func TestDebugHelpersAllocFreeWhenDisabled(t *testing.T) {
	model := shellModel{}
	msg := twitch.ChatMessage{
		ID:      "id",
		Channel: "example",
		Text:    "hello",
		RawTags: map[string]string{"room-id": "1"},
	}
	allocs := testing.AllocsPerRun(100, func() {
		debugChatMessage(model, debugEventMessageReceived, msg)
	})
	if allocs != 0 {
		t.Fatalf("debugChatMessage allocs/run = %v, want 0", allocs)
	}
	state := livechat.ConnectionState{
		Status:  livechat.ConnectionFailed,
		Channel: "example",
		Detail:  "down",
		Err:     errors.New("connection failed"),
	}
	allocs = testing.AllocsPerRun(100, func() {
		debugConnectionState(model, debugEventConnectionStateReceived, state)
	})
	if allocs != 0 {
		t.Fatalf("debugConnectionState allocs/run = %v, want 0", allocs)
	}
}
