package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// TestEmotePickerSelectionAtTheDraftCap pins FEAT-030: the picker writes the
// draft directly, so an emote chosen at 498 runes grows the draft past the
// 500-rune cap.
func TestEmotePickerSelectionAtTheDraftCap(t *testing.T) {
	cfg := config.Default()
	cfg.Features.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	draft := strings.Repeat("x", twitch.MaxChatMessageRunes-2)
	h.channel("alpha").composerText = draft

	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, tea.KeyPressMsg{Text: "pogchamp"}, tea.KeyPressMsg{Code: tea.KeyEnter})

	if got, want := h.composer(), draft+"PogChamp "; got != want {
		t.Fatalf("composer = %q, want %q (FEAT-030)", got, want)
	}
}
