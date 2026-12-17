package app

import (
	"testing"

	"github.com/worxbend/twi/internal/config"
)

func mouseFocusHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = true
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(100, 26)
	return h
}

// composerRow returns a Y coordinate inside the composer for the current
// layout, so the test follows the real geometry instead of a hard-coded row
// that silently drifts when the layout changes.
func composerRow(model shellModel) int {
	layout := model.layout()
	return layout.tabBarHeight + layout.statusHeight + layout.chat.height + layout.overlay.height
}

func TestClickFocusesComposerAndChat(t *testing.T) {
	h := mouseFocusHarness(t)
	layout := h.m.layout()

	h.m.focus = focusChat
	harnessLeftClick(h, 4, composerRow(h.m))
	if got := h.focus(); got != focusComposer {
		t.Fatalf("focus after clicking the composer = %v, want composer", got)
	}

	chatRow := layout.tabBarHeight + layout.statusHeight + 1
	harnessLeftClick(h, layout.sidebarWidth+2, chatRow)
	if got := h.focus(); got != focusChat {
		t.Fatalf("focus after clicking chat = %v, want chat", got)
	}
}

func TestMouseFocusIgnoredWhenMouseDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = false
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(100, 26)
	h.m.focus = focusChat

	harnessLeftClick(h, 4, composerRow(h.m))
	if got := h.focus(); got != focusChat {
		t.Fatalf("focus changed to %v with mouse support disabled", got)
	}
}

func TestClickComposerWithInspectOverlayOpen(t *testing.T) {
	h := mouseFocusHarness(t)
	h.m.overlays.active = overlayInspect
	h.m.focus = focusChat
	layout := h.m.layout()
	if layout.overlay.height <= 0 {
		t.Fatal("test setup: inspect overlay not laid out")
	}

	// Clicking inside the inspect overlay must not hit-test the composer.
	overlayRow := layout.tabBarHeight + layout.statusHeight + layout.chat.height + 1
	harnessLeftClick(h, 4, overlayRow)
	if got := h.focus(); got != focusChat {
		t.Fatalf("focus after clicking inspect overlay = %v, want chat", got)
	}

	// Clicking below the inspect overlay lands on the composer.
	harnessLeftClick(h, 4, composerRow(h.m))
	if got := h.focus(); got != focusComposer {
		t.Fatalf("focus after clicking composer below inspect overlay = %v, want composer", got)
	}
}
