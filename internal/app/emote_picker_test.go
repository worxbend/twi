package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// TestEmotePickerSelectionAtTheDraftCap checks FEAT-030: an emote chosen at
// 498 runes stops at the 500-rune cap, and the composer says so.
func TestEmotePickerSelectionAtTheDraftCap(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	draft := strings.Repeat("x", twitch.MaxChatMessageRunes-2)
	h.channel("alpha").composerText = draft

	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, tea.KeyPressMsg{Text: "pogchamp"}, tea.KeyPressMsg{Code: tea.KeyEnter})

	if got, want := h.composer(), draft+"Po"; got != want {
		t.Fatalf("composer = %q, want %q (FEAT-030)", got, want)
	}
	if got := h.channel("alpha").sendFeedback; got != draftCappedFeedback {
		t.Fatalf("feedback = %q, want %q", got, draftCappedFeedback)
	}
}
