package app

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/worxbend/twi/internal/config"
)

// overlayOpener opens one overlay through the entry point its key, chord or
// command reaches.
type overlayOpener struct {
	kind overlayKind
	open func(*shellModel)
}

var overlayOpeners = []overlayOpener{
	{overlayPalette, func(m *shellModel) { m.toggleCommandPalette() }},
	{overlayInspect, func(m *shellModel) { m.toggleInspect() }},
	{overlayTheme, func(m *shellModel) { m.toggleThemeSettings() }},
	{overlayEmotes, func(m *shellModel) { m.toggleEmotePicker() }},
	{overlayChannels, func(m *shellModel) { _ = m.openChannelPicker() }},
	{overlayCategory, func(m *shellModel) { _ = m.openCategoryPicker() }},
}

func overlayHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = true
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(120, 26)
	return h
}

// TestOverlaysAreMutuallyExclusive opens every overlay after every other one
// (SHELL-011, FEAT-001): only the second may be open, and leaving the theme
// picker this way reverts its live preview as Esc does.
func TestOverlaysAreMutuallyExclusive(t *testing.T) {
	for _, first := range overlayOpeners {
		for _, second := range overlayOpeners {
			if first.kind == second.kind {
				continue
			}
			t.Run(string(first.kind)+" then "+string(second.kind), func(t *testing.T) {
				h := overlayHarness(t)
				original := h.m.theme
				first.open(&h.m)
				if got := h.openOverlays(); !slices.Equal(got, []overlayKind{first.kind}) {
					t.Fatalf("open after %s = %v, want only it", first.kind, got)
				}
				if first.kind == overlayTheme {
					h.m.moveThemeSettingsSelection(1)
					if h.m.theme == original {
						t.Fatal("test setup: theme preview did not change the palette")
					}
				}

				second.open(&h.m)

				if got := h.openOverlays(); !slices.Equal(got, []overlayKind{second.kind}) {
					t.Fatalf("open after %s then %s = %v, want only %s", first.kind, second.kind, got, second.kind)
				}
				if second.kind != overlayTheme && h.m.theme != original {
					t.Fatalf("theme after leaving %s = %+v, want the original palette", first.kind, h.m.theme)
				}
			})
		}
	}
}

// TestPasteGoesToTheOpenOverlay pins where pasted text lands while each
// overlay is open: the searchable ones take it as query text, the theme page
// drops it, and the inspect panel leaves it to the composer.
func TestPasteGoesToTheOpenOverlay(t *testing.T) {
	queries := map[overlayKind]func(m shellModel) string{
		overlayPalette:  func(m shellModel) string { return m.overlays.palette.query },
		overlayEmotes:   func(m shellModel) string { return m.overlays.emotePicker.query },
		overlayChannels: func(m shellModel) string { return m.overlays.channelPicker.query },
		overlayCategory: func(m shellModel) string { return m.overlays.categoryPicker.query },
	}
	for _, opener := range overlayOpeners {
		t.Run(string(opener.kind), func(t *testing.T) {
			h := overlayHarness(t)
			h.m.focus = focusComposer
			opener.open(&h.m)

			h.send(tea.PasteMsg{Content: "zed"})

			wantComposer := ""
			if opener.kind == overlayInspect {
				wantComposer = "zed"
			}
			if got := h.composer(); got != wantComposer {
				t.Fatalf("composer after paste = %q, want %q", got, wantComposer)
			}
			if query, ok := queries[opener.kind]; ok {
				if got := query(h.m); got != "zed" {
					t.Fatalf("%s query after paste = %q, want %q", opener.kind, got, "zed")
				}
			}
		})
	}
}
