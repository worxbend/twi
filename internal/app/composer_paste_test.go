package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func composerTestModel(t *testing.T) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	clock := &appFakeClock{now: time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)}
	model := newMockModelWithClock("example", cfg, clock)
	model.focus = focusComposer
	return model
}

// TestComposerPasteCollapsesLineBreaks keeps a multi-line paste visible as the
// single line it will actually be sent as, rather than letting the transport
// silently rewrite it at send time.
func TestComposerPasteCollapsesLineBreaks(t *testing.T) {
	model := composerTestModel(t)
	insertComposerText(&model, "first line\nsecond line\r\nthird")

	got := activeChannelState(model).composer.text
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("composerText = %q, still contains a line break", got)
	}
	if want := "first line second line  third"; got != want {
		t.Fatalf("composerText = %q, want %q", got, want)
	}
}

func TestComposerPasteCapsAtTwitchLimit(t *testing.T) {
	model := composerTestModel(t)
	insertComposerText(&model, strings.Repeat("x", 700))

	state := activeChannelState(model)
	if runes := []rune(state.composer.text); len(runes) != twitch.MaxChatMessageRunes {
		t.Fatalf("composer holds %d runes, want %d", len(runes), twitch.MaxChatMessageRunes)
	}
	if state.composer.notice.text != draftCappedFeedback {
		t.Fatalf("notice = %q after the composer capped a paste, want %q", state.composer.notice.text, draftCappedFeedback)
	}
}

func TestComposerPasteDropsControlCharacters(t *testing.T) {
	model := composerTestModel(t)
	insertComposerText(&model, "hel\x07lo\x1b[31m")

	if got, want := activeChannelState(model).composer.text, "hello[31m"; got != want {
		t.Fatalf("composerText = %q, want %q", got, want)
	}
}

// TestComposerKeyEditing checks that composer keys follow the shared line
// editor's rules. Space at the 500-rune cap is refused (FEAT-030). ctrl+h is
// backspace, and typed text is sanitized like a paste: a tab becomes a space
// and a C1 control is dropped (SHELL-019).
func TestComposerKeyEditing(t *testing.T) {
	full := strings.Repeat("x", twitch.MaxChatMessageRunes)
	tests := []struct {
		name, draft string
		key         tea.KeyPressMsg
		want        string
	}{
		{name: "space at the cap is refused (FEAT-030)", draft: full, key: tea.KeyPressMsg{Code: tea.KeySpace}, want: full},
		{name: "ctrl+h is backspace (SHELL-019)", draft: "g" + thumbsUpMedium, key: tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl}, want: "g"},
		{name: "typed tab becomes a space (SHELL-019)", draft: "a", key: tea.KeyPressMsg{Text: "\t"}, want: "a "},
		{name: "typed C1 control is dropped (SHELL-019)", draft: "a", key: tea.KeyPressMsg{Text: "\u009b"}, want: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "alpha", config.Default(), nil)
			h.press(tea.KeyPressMsg{Code: tea.KeyTab})
			h.channel("alpha").composer.text = tt.draft

			h.press(tt.key)

			if got := h.composer(); got != tt.want {
				t.Fatalf("composer = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestComposerTypingStillWorks(t *testing.T) {
	model := composerTestModel(t)
	for _, r := range "gg wp" {
		updated, _ := model.Update(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated.(shellModel)
	}
	if got, want := activeChannelState(model).composer.text, "gg wp"; got != want {
		t.Fatalf("composerText = %q, want %q", got, want)
	}
}

// TestComposerPasteArrivesThroughUpdate covers the real path: bracketed paste
// reaches the model as one native paste event, not as individual keystrokes.
func TestComposerPasteArrivesThroughUpdate(t *testing.T) {
	model := composerTestModel(t)
	updated, _ := model.Update(tea.PasteMsg{Content: "one\ntwo"})
	model = updated.(shellModel)

	if got, want := activeChannelState(model).composer.text, "one two"; got != want {
		t.Fatalf("composerText = %q, want %q", got, want)
	}
}
