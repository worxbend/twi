package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
)

func TestMockShellFocusHelpAndComposerInput(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)

	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	if got, want := h.focus(), focusComposer; got != want {
		t.Fatalf("focus after tab = %v, want %v", got, want)
	}
	if !strings.Contains(h.view(), "focus=composer") {
		t.Fatalf("composer focus marker missing:\n%s", h.view())
	}

	for _, msg := range []tea.KeyPressMsg{
		{Text: string([]rune{'h', 'i'})},
		{Code: tea.KeySpace},
		{Text: string([]rune{'q'})},
	} {
		if cmd := h.press(msg); cmd != nil {
			t.Fatalf("composer input returned command for %#v", msg)
		}
	}
	if got, want := h.composer(), "hi q"; got != want {
		t.Fatalf("composer text = %q, want %q", got, want)
	}
	if !strings.Contains(h.view(), "hi q") {
		t.Fatalf("composer view missing typed text:\n%s", h.view())
	}

	// "?" is a literal character while the composer has focus, not the help
	// hotkey - otherwise it could never be typed into a message.
	h.press(tea.KeyPressMsg{Text: string([]rune{'?'})})
	if h.m.helpExpanded {
		t.Fatal("? toggled help while typing a message, want it inserted as text")
	}
	if got, want := h.composer(), "hi q?"; got != want {
		t.Fatalf("composer text = %q, want %q", got, want)
	}

	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	if got, want := h.focus(), focusChat; got != want {
		t.Fatalf("focus after second tab = %v, want %v", got, want)
	}

	// Away from the composer it is the help hotkey again.
	h.press(tea.KeyPressMsg{Text: string([]rune{'?'})})
	if !h.m.helpExpanded {
		t.Fatal("helpExpanded = false after ? outside the composer, want true")
	}
	if !strings.Contains(h.view(), "pgup/pgdn") {
		t.Fatalf("expanded help missing page key hint:\n%s", h.view())
	}
	if cmd := h.press(tea.KeyPressMsg{Text: string([]rune{'q'})}); cmd == nil {
		t.Fatal("q from chat focus returned nil command, want tea.Quit")
	}
}

func TestCycleFocusAlternatesChatAndComposer(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	if model.focus != focusChat {
		t.Fatalf("initial focus = %v, want chat", model.focus)
	}
	model.cycleFocus()
	if model.focus != focusComposer {
		t.Fatalf("focus after 1 cycle = %v, want composer", model.focus)
	}
	model.cycleFocus()
	if model.focus != focusChat {
		t.Fatalf("focus after 2 cycles = %v, want chat", model.focus)
	}
}
