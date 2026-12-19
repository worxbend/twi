package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/config"
)

func keymapHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = true
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(120, 26)
	return h
}

func TestInsertKeysFocusComposerAndEscReturnsToChat(t *testing.T) {
	for _, key := range []rune{'i', 'o', 'a'} {
		h := keymapHarness(t)
		h.typeText(string(key))
		if h.focus() != focusComposer {
			t.Fatalf("focus after %q = %v, want composer", string(key), h.focus())
		}
		if got := h.composer(); got != "" {
			t.Fatalf("%q leaked into the draft: %q", string(key), got)
		}

		// Once in the composer the same rune is ordinary text again.
		h.typeText(string(key))
		if got, want := h.composer(), string(key); got != want {
			t.Fatalf("composer text = %q, want %q", got, want)
		}

		h.press(tea.KeyPressMsg{Code: tea.KeyEsc})
		if h.focus() != focusChat {
			t.Fatalf("focus after esc = %v, want chat", h.focus())
		}
		// esc leaves insert mode without discarding the draft.
		if got, want := h.composer(), string(key); got != want {
			t.Fatalf("draft after esc = %q, want %q", got, want)
		}
	}
}

func TestVimSelectionAndInspectKeys(t *testing.T) {
	h := keymapHarness(t)
	if len(h.messages()) < 2 {
		t.Fatalf("test setup: %d seeded messages, want at least 2", len(h.messages()))
	}

	// The first k selects the newest message; the second moves up from it.
	h.typeText("k")
	if h.reply() == nil {
		t.Fatal("replyTo after k = nil, want a selected message")
	}
	newest := *h.reply()
	h.typeText("k")
	older := h.reply()
	if older == nil || *older == newest {
		t.Fatalf("replyTo after a second k = %#v, want an older message than %#v", older, newest)
	}
	h.typeText("j")
	if got := h.reply(); got == nil || *got != newest {
		t.Fatalf("replyTo after j = %#v, want back to %#v", got, newest)
	}

	h.typeText("K")
	if !h.overlayOpen(overlayInspect) {
		t.Fatal("inspect closed after K, want open")
	}
}

func TestSpaceLeaderTogglesSidebarOpensPickerAndClosesChannel(t *testing.T) {
	h := keymapHarness(t)
	if harnessLayout(h).sidebarWidth <= 0 {
		t.Fatal("test setup: sidebar not visible with two channels")
	}

	// space is only a leader outside the composer.
	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	if !h.m.leaderPending {
		t.Fatal("leaderPending after space = false, want true")
	}
	h.typeText("e")
	if h.m.leaderPending {
		t.Fatal("leaderPending after the chord completed = true, want false")
	}
	if harnessLayout(h).sidebarWidth != 0 {
		t.Fatal("sidebar still visible after space+e, want hidden")
	}

	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	h.typeText("e")
	if harnessLayout(h).sidebarWidth <= 0 {
		t.Fatal("sidebar hidden after a second space+e, want visible")
	}

	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	h.typeText("c")
	if !h.overlayOpen(overlayChannels) {
		t.Fatal("channelPicker.open after space+c = false, want true")
	}
	h.press(tea.KeyPressMsg{Code: tea.KeyEsc})

	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	h.typeText("x")
	if got := harnessChannelNames(h); len(got) != 1 || got[0] != "beta" {
		t.Fatalf("channels after space+x = %#v, want [beta]", got)
	}
}

func TestSpaceIsLiteralInComposerAndUnboundLeaderKeysCancel(t *testing.T) {
	h := keymapHarness(t)
	focusComposerByKey(h)
	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	if h.m.leaderPending {
		t.Fatal("space armed the leader from the composer, want a literal space")
	}
	if got, want := h.composer(), " "; got != want {
		t.Fatalf("composer text = %q, want %q", got, want)
	}

	leaveComposerByKey(h)
	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	h.typeText("z")
	if h.m.leaderPending {
		t.Fatal("leaderPending after an unbound chord key = true, want false")
	}
	if len(h.openOverlays()) != 0 {
		t.Fatal("an unbound chord key opened an overlay")
	}
}

func TestSidebarFocusNavigatesSwitchesAndCloses(t *testing.T) {
	h := keymapHarness(t)
	focusSidebarByKey(h)

	h.typeText("j")
	if got, want := h.m.panes.sidebarSelected, 1; got != want {
		t.Fatalf("selection after j = %d, want %d", got, want)
	}
	h.typeText("l")
	if got, want := harnessActiveChannel(h), "beta"; got != want {
		t.Fatalf("active channel after l = %q, want %q", got, want)
	}

	// The close affordance only appears on the focused, highlighted row, at
	// its end against the pane border.
	if !strings.Contains(h.view(), chrome.SidebarClose+"│") {
		t.Fatalf("focused sidebar missing the close affordance:\n%s", h.view())
	}

	h.typeText("x")
	if got := harnessChannelNames(h); len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("channels after x = %#v, want [alpha]", got)
	}
	if h.focus() != focusSidebar {
		t.Fatalf("focus after x = %v, want the sidebar kept", h.focus())
	}
	h.typeText("h")
	if h.focus() != focusChat {
		t.Fatalf("focus after h = %v, want chat", h.focus())
	}
}

func TestTabCycleIncludesTheSidebarOnlyWhenVisible(t *testing.T) {
	h := keymapHarness(t)
	focusComposerByKey(h)
	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	if h.focus() != focusSidebar {
		t.Fatalf("focus after tab from composer = %v, want the visible sidebar", h.focus())
	}

	h.m.panes.sidebarVisibility = sidebarHidden
	focusComposerByKey(h)
	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	if h.focus() != focusChat {
		t.Fatalf("focus after tab with a hidden sidebar = %v, want chat", h.focus())
	}
}

// TestFooterFollowsTheFocusedSurface covers FEAT-024: the sidebar, the
// Stream Info tab and the pickers had keys that no help surface named. The
// one-line footer now lists the keys of the surface that has them.
func TestFooterFollowsTheFocusedSurface(t *testing.T) {
	tests := []struct {
		name  string
		setup func(h *shellHarness)
		want  string
	}{
		{name: "chat view", setup: func(*shellHarness) {}, want: "ctrl+p"},
		{name: "focused sidebar", setup: focusSidebarByKey, want: "x/d/delete close"},
		{name: "stream info tab", setup: func(h *shellHarness) { h.press(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt}) }, want: "ctrl+s save"},
		{name: "open picker", setup: func(h *shellHarness) { h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}) }, want: "pgup/pgdn page"},
		{name: "open inspect", setup: func(h *shellHarness) { h.press(tea.KeyPressMsg{Text: "K"}) }, want: "y copy text"},
		{name: "focused composer", setup: focusComposerByKey, want: "home/ctrl+a start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := keymapHarness(t)
			h.resize(140, 26)
			tt.setup(h)

			rows := strings.Split(h.view(), "\n")
			if footer := rows[len(rows)-1]; !strings.Contains(footer, tt.want) {
				t.Fatalf("footer = %q, want it to name %q", footer, tt.want)
			}
		})
	}
}

func TestFooterIgnoresInspectOutsideChatFocus(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, h *shellHarness)
		want  string
	}{
		{
			name: "focused sidebar",
			setup: func(t *testing.T, h *shellHarness) {
				h.press(tea.KeyPressMsg{Text: "K"})
				focusSidebarByKey(h)
				if !h.overlayOpen(overlayInspect) || h.focus() != focusSidebar {
					t.Fatalf("inspect=%v focus=%v, want open+sidebar", h.overlayOpen(overlayInspect), h.focus())
				}
			},
			want: "x/d/delete close",
		},
		{
			name: "stream info tab",
			setup: func(t *testing.T, h *shellHarness) {
				h.press(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt})
				executePaletteQuery(h, "toggle inspect panel")
				if !h.overlayOpen(overlayInspect) {
					t.Fatal("inspect overlay did not open on stream info tab")
				}
			},
			want: "ctrl+s save",
		},
		{
			name: "focused composer",
			setup: func(t *testing.T, h *shellHarness) {
				h.press(tea.KeyPressMsg{Text: "K"})
				focusComposerByKey(h)
				if !h.overlayOpen(overlayInspect) || h.focus() != focusComposer {
					t.Fatalf("inspect=%v focus=%v, want open+composer", h.overlayOpen(overlayInspect), h.focus())
				}
			},
			want: "home/ctrl+a start",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := keymapHarness(t)
			h.resize(140, 26)
			tt.setup(t, h)

			rows := strings.Split(h.view(), "\n")
			footer := rows[len(rows)-1]
			if !strings.Contains(footer, tt.want) {
				t.Fatalf("footer = %q, want it to name %q", footer, tt.want)
			}
			if strings.Contains(footer, "y copy text") {
				t.Fatalf("footer = %q, must not advertise inspect copy keys", footer)
			}
		})
	}
}

func TestFooterIgnoresChatFocusOnFullBodyTab(t *testing.T) {
	tests := []struct {
		name      string
		focusChat func(h *shellHarness)
		forbid    string
	}{
		{name: "from focused composer", focusChat: focusComposerByKey, forbid: "home/ctrl+a start"},
		{name: "from focused sidebar", focusChat: focusSidebarByKey, forbid: "x/d/delete close"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := keymapHarness(t)
			h.resize(140, 26)
			tt.focusChat(h)
			h.press(tea.KeyPressMsg{Code: '3', Mod: tea.ModAlt})
			if !harnessShowsActiveTab(h, " 3 Misc ") {
				t.Fatalf("expected Misc tab active after alt+3:\n%s", h.view())
			}

			rows := strings.Split(h.view(), "\n")
			footer := rows[len(rows)-1]
			if !strings.Contains(footer, "ctrl+p") {
				t.Fatalf("footer = %q, want global shortcuts", footer)
			}
			if strings.Contains(footer, tt.forbid) {
				t.Fatalf("footer = %q, must not advertise chat-tab focus key %q on full-body tab", footer, tt.forbid)
			}
		})
	}
}
