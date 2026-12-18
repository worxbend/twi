package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// divergentGraphemeTexts are texts that rivo/uniseg and x/ansi once measured
// differently: keycaps and a text character with VS16 (1 cell against 2),
// U+2630 (1 against 2) and U+2E3B (4 against 1). termtext cut rows with one
// measure while lipgloss and the frame checks joined them with the other, so
// one such message made the whole frame wrap.
var divergentGraphemeTexts = []string{
	"vote 1\uFE0F\u20E3 or 2\uFE0F\u20E3",
	"a\uFE0F",
	"\u2630",
	"\u2E3B",
}

var graphemeLayoutSizes = []struct{ width, height int }{{80, 24}, {120, 40}, {60, 20}}

func TestViewKeepsItsShapeWithDivergentGraphemes(t *testing.T) {
	at := time.Date(2026, 8, 1, 20, 20, 0, 0, time.UTC)
	for _, size := range graphemeLayoutSizes {
		for _, text := range divergentGraphemeTexts {
			t.Run(fmt.Sprintf("%dx%d/%+q", size.width, size.height, text), func(t *testing.T) {
				h := newScreenshotHarness(t, "claude", "inline", size.width, size.height)
				h.resize(size.width, size.height)
				harnessSeedSettled(h, []twitch.ChatMessage{{
					ID: "g1", Channel: "pixelforge", AuthorLogin: "viewer", DisplayName: "viewer",
					Text: text, Timestamp: at,
				}})
				harnessDropReveals(h)
				view := h.view()
				assertFrameShape(t, view, size.width, size.height)
				if !strings.Contains(view, text) {
					t.Fatalf("view does not show %+q:\n%s", text, view)
				}
			})
		}
	}
}

func TestPaletteKeepsItsShapeWithDivergentGraphemeQuery(t *testing.T) {
	for _, size := range graphemeLayoutSizes {
		for _, text := range divergentGraphemeTexts {
			t.Run(fmt.Sprintf("%dx%d/%+q", size.width, size.height, text), func(t *testing.T) {
				h := newScreenshotHarness(t, "claude", "inline", size.width, size.height)
				h.resize(size.width, size.height)
				h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
				h.typeText(text)
				if !h.overlayOpen(overlayPalette) {
					t.Fatal("palette closed after ctrl+p and a query, want open")
				}
				assertFrameShape(t, h.view(), size.width, size.height)
			})
		}
	}
}

// assertFrameShape checks the unstyled frame is exactly height lines of
// exactly width cells, by lipgloss and by termtext alike.
func assertFrameShape(t *testing.T, view string, width, height int) {
	t.Helper()
	assertViewFits(t, view, width, height)
	assertLinesExactWidth(t, view, width)
	for i, line := range strings.Split(view, "\n") {
		if got := termtext.Width(line); got != width {
			t.Fatalf("line %d termtext width = %d, want %d:\n%s", i+1, got, width, view)
		}
	}
}
