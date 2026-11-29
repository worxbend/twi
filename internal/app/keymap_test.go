package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
)

func keymapModel(t *testing.T) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = true
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newMockModel("alpha", cfg)
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 26})
	return updated.(shellModel)
}

func press(model shellModel, msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	updated, cmd := model.Update(msg)
	return updated.(shellModel), cmd
}

func pressRune(model shellModel, r rune) (shellModel, tea.Cmd) {
	return press(model, tea.KeyPressMsg{Text: string([]rune{r})})
}

func TestInsertKeysFocusComposerAndEscReturnsToChat(t *testing.T) {
	for _, key := range []rune{'i', 'o', 'a'} {
		model := keymapModel(t)
		model, _ = pressRune(model, key)
		if model.focus != focusComposer {
			t.Fatalf("focus after %q = %v, want composer", string(key), model.focus)
		}
		if got := model.activeChannelState().composer.text; got != "" {
			t.Fatalf("%q leaked into the draft: %q", string(key), got)
		}

		// Once in the composer the same rune is ordinary text again.
		model, _ = pressRune(model, key)
		if got, want := model.activeChannelState().composer.text, string(key); got != want {
			t.Fatalf("composer text = %q, want %q", got, want)
		}

		model, _ = press(model, tea.KeyPressMsg{Code: tea.KeyEsc})
		if model.focus != focusChat {
			t.Fatalf("focus after esc = %v, want chat", model.focus)
		}
		// esc leaves insert mode without discarding the draft.
		if got, want := model.activeChannelState().composer.text, string(key); got != want {
			t.Fatalf("draft after esc = %q, want %q", got, want)
		}
	}
}

func TestVimSelectionAndInspectKeys(t *testing.T) {
	model := keymapModel(t)
	state := model.activeChannelState()
	if len(state.timeline.messages) < 2 {
		t.Fatalf("test setup: %d seeded messages, want at least 2", len(state.timeline.messages))
	}

	// The first k selects the newest message; the second moves up from it.
	model, _ = pressRune(model, 'k')
	if model.activeChannelState().composer.replyTo == nil {
		t.Fatal("replyTo after k = nil, want a selected message")
	}
	newest := *model.activeChannelState().composer.replyTo
	model, _ = pressRune(model, 'k')
	older := model.activeChannelState().composer.replyTo
	if older == nil || *older == newest {
		t.Fatalf("replyTo after a second k = %#v, want an older message than %#v", older, newest)
	}
	model, _ = pressRune(model, 'j')
	if got := model.activeChannelState().composer.replyTo; got == nil || *got != newest {
		t.Fatalf("replyTo after j = %#v, want back to %#v", got, newest)
	}

	model, _ = pressRune(model, 'K')
	if model.overlays.active != overlayInspect {
		t.Fatal("inspect closed after K, want open")
	}
}

func TestSpaceLeaderTogglesSidebarOpensPickerAndClosesChannel(t *testing.T) {
	model := keymapModel(t)
	if model.layout().sidebarWidth <= 0 {
		t.Fatal("test setup: sidebar not visible with two channels")
	}

	// space is only a leader outside the composer.
	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeySpace})
	if !model.leaderPending {
		t.Fatal("leaderPending after space = false, want true")
	}
	model, _ = pressRune(model, 'e')
	if model.leaderPending {
		t.Fatal("leaderPending after the chord completed = true, want false")
	}
	if model.layout().sidebarWidth != 0 {
		t.Fatal("sidebar still visible after space+e, want hidden")
	}

	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeySpace})
	model, _ = pressRune(model, 'e')
	if model.layout().sidebarWidth <= 0 {
		t.Fatal("sidebar hidden after a second space+e, want visible")
	}

	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeySpace})
	model, _ = pressRune(model, 'c')
	if model.overlays.active != overlayChannels {
		t.Fatal("channelPicker.open after space+c = false, want true")
	}
	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeyEsc})

	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeySpace})
	model, _ = pressRune(model, 'x')
	if got := model.channels.channelNames(); len(got) != 1 || got[0] != "beta" {
		t.Fatalf("channels after space+x = %#v, want [beta]", got)
	}
}

func TestSpaceIsLiteralInComposerAndUnboundLeaderKeysCancel(t *testing.T) {
	model := keymapModel(t)
	model.focus = focusComposer
	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeySpace})
	if model.leaderPending {
		t.Fatal("space armed the leader from the composer, want a literal space")
	}
	if got, want := model.activeChannelState().composer.text, " "; got != want {
		t.Fatalf("composer text = %q, want %q", got, want)
	}

	model.focus = focusChat
	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeySpace})
	model, _ = pressRune(model, 'z')
	if model.leaderPending {
		t.Fatal("leaderPending after an unbound chord key = true, want false")
	}
	if model.anyOverlayOpen() {
		t.Fatal("an unbound chord key opened an overlay")
	}
}

func TestSidebarFocusNavigatesSwitchesAndCloses(t *testing.T) {
	model := keymapModel(t)
	model.focus = focusSidebar
	model.syncSidebarSelectionToActive()

	model, _ = pressRune(model, 'j')
	if got, want := model.panes.sidebarSelected, 1; got != want {
		t.Fatalf("selection after j = %d, want %d", got, want)
	}
	model, _ = pressRune(model, 'l')
	if got, want := model.activeChannelName(), "beta"; got != want {
		t.Fatalf("active channel after l = %q, want %q", got, want)
	}

	// The close affordance only appears on the focused, highlighted row.
	if !strings.Contains(model.View().Content, sidebarCloseAffordance) {
		t.Fatalf("focused sidebar missing the close affordance:\n%s", model.View().Content)
	}

	model, _ = pressRune(model, 'x')
	if got := model.channels.channelNames(); len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("channels after x = %#v, want [alpha]", got)
	}

	model.focus = focusSidebar
	model, _ = pressRune(model, 'h')
	if model.focus != focusChat {
		t.Fatalf("focus after h = %v, want chat", model.focus)
	}
}

func TestTabCycleIncludesTheSidebarOnlyWhenVisible(t *testing.T) {
	model := keymapModel(t)
	model.focus = focusComposer
	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeyTab})
	if model.focus != focusSidebar {
		t.Fatalf("focus after tab from composer = %v, want the visible sidebar", model.focus)
	}

	model.panes.sidebarVisibility = sidebarHidden
	model.focus = focusComposer
	model, _ = press(model, tea.KeyPressMsg{Code: tea.KeyTab})
	if model.focus != focusChat {
		t.Fatalf("focus after tab with a hidden sidebar = %v, want chat", model.focus)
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
		{name: "focused sidebar", setup: func(h *shellHarness) { h.m.focus = focusSidebar }, want: "x/d/delete: close"},
		{name: "stream info tab", setup: func(h *shellHarness) { h.press(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt}) }, want: "ctrl+s: save"},
		{name: "open picker", setup: func(h *shellHarness) { h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}) }, want: "pgup/pgdn: page"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.UI.AnimationMode = "off"
			cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
			h := newMockHarness(t, "alpha", cfg, nil)
			h.resize(140, 26)
			tt.setup(h)

			rows := strings.Split(h.view(), "\n")
			if footer := rows[len(rows)-1]; !strings.Contains(footer, tt.want) {
				t.Fatalf("footer = %q, want it to name %q", footer, tt.want)
			}
		})
	}
}
