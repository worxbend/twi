package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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
	h.channel("alpha").composer.text = draft

	h.press(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl}, tea.KeyPressMsg{Text: "pogchamp"}, tea.KeyPressMsg{Code: tea.KeyEnter})

	if got, want := h.composer(), draft+"Po"; got != want {
		t.Fatalf("composer = %q, want %q (FEAT-030)", got, want)
	}
	if got := h.channel("alpha").sending.feedback; got != draftCappedFeedback {
		t.Fatalf("feedback = %q, want %q", got, draftCappedFeedback)
	}
}

func TestEmotePickerOpensFiltersExecutesAndCloses(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 18

	updated, cmd := model.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("open emote picker returned command %#v, want nil", cmd)
	}
	if model.overlays.active != overlayEmotes {
		t.Fatal("emotePicker.open = false, want true")
	}
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Emote search", "Kappa"} {
		if !strings.Contains(view, want) {
			t.Fatalf("emote picker view missing %q:\n%s", want, view)
		}
	}

	updated, _ = model.Update(tea.KeyPressMsg{Text: string([]rune("champ"))})
	model = updated.(shellModel)
	if got, want := model.overlays.emotePicker.query, "champ"; got != want {
		t.Fatalf("emote picker query = %q, want %q", got, want)
	}
	entries := model.visibleEmotePickerEntries()
	if len(entries) != 1 || entries[0].Name != "PogChamp" {
		t.Fatalf("filtered entries = %#v, want only PogChamp", entries)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	if model.overlays.active == overlayEmotes {
		t.Fatal("emotePicker.open after enter = true, want false")
	}
	if got, want := model.activeChannelState().composer.text, "PogChamp "; got != want {
		t.Fatalf("composer text after emote picker selection = %q, want %q", got, want)
	}
}

func TestEmotePickerEscCancelsWithoutInserting(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 18

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	if model.overlays.active == overlayEmotes {
		t.Fatal("emotePicker.open after esc = true, want false")
	}
	if model.activeChannelState().composer.text != "" {
		t.Fatalf("composerText after esc = %q, want empty", model.activeChannelState().composer.text)
	}
}

func TestEmotePickerAndCommandPaletteAreMutuallyExclusive(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 18

	updated, _ := model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if model.overlays.active != overlayPalette {
		t.Fatal("palette.open = false after ctrl+p, want true")
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if model.overlays.active != overlayEmotes || model.overlays.active == overlayPalette {
		t.Fatalf("expected emote picker open and palette closed; emotePicker=%v palette=%v", model.overlays.active == overlayEmotes, model.overlays.active == overlayPalette)
	}

	updated, _ = model.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	model = updated.(shellModel)
	if model.overlays.active != overlayPalette || model.overlays.active == overlayEmotes {
		t.Fatalf("expected palette open and emote picker closed; palette=%v emotePicker=%v", model.overlays.active == overlayPalette, model.overlays.active == overlayEmotes)
	}
}
