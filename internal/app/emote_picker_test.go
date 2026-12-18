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
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	draft := strings.Repeat("x", twitch.MaxChatMessageRunes-2)
	h.setComposer(draft)

	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, tea.KeyPressMsg{Text: "pogchamp"}, tea.KeyPressMsg{Code: tea.KeyEnter})

	if got, want := h.composer(), draft+"Po"; got != want {
		t.Fatalf("composer = %q, want %q (FEAT-030)", got, want)
	}
	if got := h.notice(); got != draftCappedFeedback {
		t.Fatalf("notice = %q, want %q", got, draftCappedFeedback)
	}
}

func TestEmotePickerOpensFiltersExecutesAndCloses(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 18)

	if cmd := h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}); cmd != nil {
		t.Fatalf("open emote picker returned command %#v, want nil", cmd)
	}
	if !h.overlayOpen(overlayEmotes) {
		t.Fatal("emotePicker.open = false, want true")
	}
	// The pane title names the overlay once; the prompt row carries the
	// placeholder and the match count, and a known source badges its row.
	view := h.view()
	for _, want := range []string{"Emote Search", "❯ search emotes", "28 emotes", "Kappa", "global", "emoji"} {
		if !strings.Contains(view, want) {
			t.Fatalf("emote picker view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Emote search") {
		t.Fatalf("emote picker repeats its title inside the pane:\n%s", view)
	}

	h.typeText("champ")
	if got, want := h.m.overlays.emotePicker.Query, "champ"; got != want {
		t.Fatalf("emote picker query = %q, want %q", got, want)
	}
	entries := visibleEmotePickerEntries(h.m)
	if len(entries) != 1 || entries[0].Name != "PogChamp" {
		t.Fatalf("filtered entries = %#v, want only PogChamp", entries)
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyEnter})
	if h.overlayOpen(overlayEmotes) {
		t.Fatal("emotePicker.open after enter = true, want false")
	}
	if got, want := h.composer(), "PogChamp "; got != want {
		t.Fatalf("composer text after emote picker selection = %q, want %q", got, want)
	}
}

func TestEmotePickerEscCancelsWithoutInserting(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 18)

	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyEsc})
	if h.overlayOpen(overlayEmotes) {
		t.Fatal("emotePicker.open after esc = true, want false")
	}
	if h.composer() != "" {
		t.Fatalf("composerText after esc = %q, want empty", h.composer())
	}
}

func TestEmotePickerAndCommandPaletteAreMutuallyExclusive(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(88, 18)

	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if !h.overlayOpen(overlayPalette) {
		t.Fatal("palette.open = false after ctrl+p, want true")
	}

	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if !h.overlayOpen(overlayEmotes) || h.overlayOpen(overlayPalette) {
		t.Fatalf("expected emote picker open and palette closed; emotePicker=%v palette=%v", h.overlayOpen(overlayEmotes), h.overlayOpen(overlayPalette))
	}

	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if !h.overlayOpen(overlayPalette) || h.overlayOpen(overlayEmotes) {
		t.Fatalf("expected palette open and emote picker closed; palette=%v emotePicker=%v", h.overlayOpen(overlayPalette), h.overlayOpen(overlayEmotes))
	}
}
