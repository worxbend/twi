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
	layout := harnessLayout(h)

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

	harnessLeftClick(h, 4, composerRow(h.m))
	if got := h.focus(); got != focusChat {
		t.Fatalf("focus changed to %v with mouse support disabled", got)
	}
}

func TestClickComposerWithInspectOverlayOpen(t *testing.T) {
	h := mouseFocusHarness(t)
	h.typeText("K")
	layout := harnessLayout(h)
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

// TestClickAnyComposerCardRowFocusesComposer clicks every row of the
// composer card, its borders included, in the full card, the card with a
// reply chip and the compact card: each one focuses the composer.
func TestClickAnyComposerCardRowFocusesComposer(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		reply         bool
		rows          int
	}{
		{name: "card", width: 100, height: 26, rows: composerCardHeight},
		{name: "reply", width: 100, height: 26, reply: true, rows: composerCardHeight + 1},
		{name: "compact", width: 48, height: 12, rows: composerCompactHeight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := mouseFocusHarness(t)
			h.resize(tc.width, tc.height)
			if tc.reply {
				h.setReply(&composerReplyContext{MessageID: "parent", Author: "viewer", Text: "hi"})
			}
			layout := harnessLayout(h)
			if layout.composerHeight != tc.rows {
				t.Fatalf("composer is %d rows, want %d", layout.composerHeight, tc.rows)
			}
			top := layout.tabBarHeight + layout.statusHeight + layout.chat.height + layout.overlay.height
			for y := top; y < top+layout.composerHeight; y++ {
				harnessLeftClick(h, layout.chatLeft()+2, layout.tabBarHeight+layout.statusHeight+1)
				if h.focus() != focusChat {
					t.Fatalf("setup: clicking chat left focus on %v", h.focus())
				}
				harnessLeftClick(h, tc.width-1, y)
				if got := h.focus(); got != focusComposer {
					t.Fatalf("clicking composer row %d (of %d..%d) focused %v", y, top, top+layout.composerHeight-1, got)
				}
			}
			if below := top + layout.composerHeight; below < tc.height {
				harnessLeftClick(h, layout.chatLeft()+2, layout.tabBarHeight+layout.statusHeight+1)
				harnessLeftClick(h, 4, below)
				if got := h.focus(); got != focusChat {
					t.Fatalf("clicking the help bar under the card focused %v", got)
				}
			}
		})
	}
}
