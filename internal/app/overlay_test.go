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
					h.m, _ = h.m.handleThemeSettingsKey(tea.KeyPressMsg{Code: tea.KeyDown})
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

// TestOnlyFullScreenOverlaysSwallowTheMouse clicks the Stream Info tab with
// each overlay open (SHELL-011). A strip overlay leaves the tab bar visible
// and clickable; only the full-screen theme page owns every mouse event.
func TestOnlyFullScreenOverlaysSwallowTheMouse(t *testing.T) {
	for _, opener := range overlayOpeners {
		t.Run(string(opener.kind), func(t *testing.T) {
			h := overlayHarness(t)
			opener.open(&h.m)

			// "2:Stream Info" starts after " *1:Chat" plus the two-space join.
			h.send(tea.MouseClickMsg(tea.Mouse{X: 12, Y: 0, Button: tea.MouseLeft}))

			want := tabStreamInfo
			if opener.kind == overlayTheme {
				want = tabChat
			}
			if h.m.activeTab != want {
				t.Fatalf("tab after clicking Stream Info with %s open = %v, want %v", opener.kind, h.m.activeTab, want)
			}
		})
	}
}

// TestCategoryPickerLeavesTheTabBarClickable opens the category picker where
// it lives, on the Stream Info tab, and clicks back to Chat.
func TestCategoryPickerLeavesTheTabBarClickable(t *testing.T) {
	h := overlayHarness(t)
	h.send(tea.MouseClickMsg(tea.Mouse{X: 12, Y: 0, Button: tea.MouseLeft}))
	h.run(h.m.openCategoryPicker())

	h.send(tea.MouseClickMsg(tea.Mouse{X: 2, Y: 0, Button: tea.MouseLeft}))

	if h.m.activeTab != tabChat {
		t.Fatalf("tab after clicking Chat with the category picker open = %v, want chat", h.m.activeTab)
	}
	if got := h.openOverlays(); len(got) != 0 {
		t.Fatalf("open overlays after switching tabs = %v, want none", got)
	}
}

// TestWheelOverChatIsIgnoredWhileAnOverlayIsOpen pins that the wheel leaves
// chat alone under every overlay, the category picker included, once it no
// longer swallows the mouse: onMouse ignores the wheel over chat while
// any overlay is open.
func TestWheelOverChatIsIgnoredWhileAnOverlayIsOpen(t *testing.T) {
	for _, opener := range overlayOpeners {
		t.Run(string(opener.kind), func(t *testing.T) {
			h := overlayHarness(t)
			h.channel("alpha").timeline.seedSettled(numberedMockMessages("alpha", 40))
			opener.open(&h.m)
			layout := h.m.layout()

			h.send(tea.MouseWheelMsg(tea.Mouse{
				X:      layout.sidebarWidth + 2,
				Y:      layout.tabBarHeight + layout.statusHeight + 1,
				Button: tea.MouseWheelUp,
			}))

			if got := h.scroll(); got != 0 {
				t.Fatalf("scroll after a wheel-up with %s open = %d, want 0", opener.kind, got)
			}
		})
	}
}
