package app

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/twitch"
)

func TestNativePasteDoesNotInvokeShortcutsOrSend(t *testing.T) {
	for _, content := range []string{"q", "ctrl+c", "enter", "one\ntwo"} {
		h := newHarness(t, composerTestModel(t))
		cmd := h.send(tea.PasteMsg{Content: content})
		if cmd != nil {
			t.Fatalf("paste %q returned command", content)
		}
		if want := strings.ReplaceAll(content, "\n", " "); h.composer() != want {
			t.Fatalf("paste %q draft = %q, want %q", content, h.composer(), want)
		}
	}
	h := keymapHarness(t)
	if cmd := h.send(tea.PasteMsg{Content: "q"}); cmd != nil || h.focus() != focusChat {
		t.Fatal("normal-mode paste invoked action")
	}
	toggleCommandPalette(&h.m)
	cmd := h.send(tea.PasteMsg{Content: "enter\nq"})
	if cmd != nil || !h.overlayOpen(overlayPalette) || h.m.overlays.palette.Query != "enter q" {
		t.Fatal("palette paste invoked command")
	}
}

func TestNativeAltShortcutWorksWithoutPrintableText(t *testing.T) {
	h := keymapHarness(t)
	h.press(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt})
	if h.m.activeTab != tabStreamInfo {
		t.Fatal("native alt+2 did not switch tab")
	}
	h.send(tea.KeyReleaseMsg{Code: '1', Mod: tea.ModAlt})
	if h.m.activeTab != tabStreamInfo {
		t.Fatal("key release invoked tab shortcut")
	}
}

func TestNativeMouseReleaseAndDragDoNotChangeFocus(t *testing.T) {
	h := mouseFocusHarness(t)
	y := composerRow(h.m)
	for _, msg := range []tea.Msg{
		tea.MouseReleaseMsg{X: 4, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: 4, Y: y, Button: tea.MouseLeft},
	} {
		if cmd := h.send(msg); cmd != nil || h.focus() != focusChat {
			t.Fatal("release or drag invoked click")
		}
	}
	harnessLeftClick(h, 4, y)
	if h.focus() != focusComposer {
		t.Fatal("native click did not focus composer")
	}
}

func TestNativeFocusAndResizePreserveDraft(t *testing.T) {
	h := newHarness(t, composerTestModel(t))
	h.setComposer("視聴者 😀")
	for _, msg := range []tea.Msg{tea.BlurMsg{}, tea.FocusMsg{}, tea.WindowSizeMsg{Width: 32, Height: 12}, tea.WindowSizeMsg{Width: 120, Height: 30}} {
		h.send(msg)
		if h.composer() != "視聴者 😀" {
			t.Fatal("terminal event changed draft")
		}
	}
	if !h.m.terminalFocused || h.m.width != 120 || h.m.height != 30 {
		t.Fatal("terminal state not updated")
	}
}

type testChatRecorder struct {
	failures chan error
}

func (r *testChatRecorder) Errors() <-chan error { return r.failures }

func TestRecorderFailureRemainsVisibleAtNarrowWidth(t *testing.T) {
	h := keymapHarness(t)
	h.m.recorder = &testChatRecorder{failures: make(chan error, 1)}
	if got := ansi.Strip(h.statusLineAt(32)); !strings.Contains(got, "HISTORY REC") {
		t.Fatalf("capture badge hidden: %q", got)
	}
	cmd := h.send(recorderErrorMsg{err: errors.New("disk full")})
	if cmd != nil || !strings.Contains(ansi.Strip(h.statusLineAt(32)), "HISTORY ERROR disk full") {
		t.Fatal("capture failure hidden")
	}
	if nextRecorderErrorCommand(h.m) != nil {
		t.Fatal("failed recorder kept polling")
	}
}

type readOnlyChatSource struct {
	messages chan twitch.ChatMessage
	states   chan livechat.ConnectionState
}

func (r *readOnlyChatSource) Messages() <-chan twitch.ChatMessage               { return r.messages }
func (r *readOnlyChatSource) ConnectionStates() <-chan livechat.ConnectionState { return r.states }
func (r *readOnlyChatSource) Close() error                                      { return nil }

func TestReadOnlySourceCannotQueueSendAndKeepsDraft(t *testing.T) {
	h := keymapHarness(t)
	harnessUseSource(h, &readOnlyChatSource{})
	focusComposerByKey(h)
	h.setComposer("draft stays")
	cmd := queueComposerSend(&h.m)
	if cmd != nil || h.composer() != "draft stays" || len(h.sending().queue) != 0 || h.sending().active != nil {
		t.Fatal("read-only source queued send or lost draft")
	}
	if h.sending().feedback != "send unavailable for this chat source" {
		t.Fatalf("feedback = %q", h.sending().feedback)
	}
	if !strings.Contains(composerPlaceholder(h.m, ""), "Read-only history") {
		t.Fatal("read-only source not labeled")
	}
}

func TestClosedStreamsPreserveActionableFailure(t *testing.T) {
	h := keymapHarness(t)
	failed := livechat.ConnectionState{Status: livechat.ConnectionFailed, Channel: harnessActiveChannel(h), Detail: "local history read failed", Err: errors.New("corrupt database")}
	h.send(chatClientConnectionStateMsg{state: failed, ok: true})
	for _, closed := range []tea.Msg{chatClientMessageMsg{ok: false}, chatClientConnectionStateMsg{ok: false}} {
		h.send(closed)
		if got := h.status(); got.Status != livechat.ConnectionFailed || got.Detail != failed.Detail || got.Err != failed.Err {
			t.Fatalf("failure overwritten: %#v", got)
		}
	}
}

// TestComposerSendsThroughTheSenderOption pins ARCH-5: ClientOptions.Sender
// sends what the composer submits, the source sends when no Sender is given
// and it can, and only with neither is sending unavailable.
func TestComposerSendsThroughTheSenderOption(t *testing.T) {
	for _, tt := range []struct {
		name           string
		source, option bool // the source can send; the options carry a Sender
		want           string
	}{
		{name: "option over a read-only source", option: true, want: "option"},
		{name: "option over a sending source", source: true, option: true, want: "option"},
		{name: "sending source", source: true, want: "source"},
		{name: "neither", want: "nobody"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sendingSource, option := livechattest.NewFake(1), livechattest.NewFake(1)
			var source livechat.Source = &readOnlyChatSource{}
			if tt.source {
				source = sendingSource
			}
			var opts ClientOptions
			if tt.option {
				opts.Sender = option
			}
			h := newSourceHarness(t, source, opts)
			placeholder := map[bool]string{true: "Message #example", false: "Read-only history #example"}[tt.want != "nobody"]
			if view := h.view(); !strings.Contains(view, placeholder) {
				t.Fatalf("composer placeholder is not %q:\n%s", placeholder, view)
			}
			focusComposerByKey(h)
			h.setComposer("hello")

			h.run(h.press(tea.KeyPressMsg{Code: tea.KeyEnter}))

			got := "nobody"
			switch {
			case len(option.SentRequests()) == 1 && len(sendingSource.SentRequests()) == 0:
				got = "option"
			case len(sendingSource.SentRequests()) == 1 && len(option.SentRequests()) == 0:
				got = "source"
			}
			if got != tt.want {
				t.Fatalf("sent by %s (option %d, source %d requests), want %s", got, len(option.SentRequests()), len(sendingSource.SentRequests()), tt.want)
			}
			if tt.want == "nobody" && (h.sending().feedback != "send unavailable for this chat source" || h.composer() != "hello") {
				t.Fatalf("feedback = %q, draft %q; want send unavailable and the draft kept", h.sending().feedback, h.composer())
			}
		})
	}
}
