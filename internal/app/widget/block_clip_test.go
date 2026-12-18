package widget

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// cutEscape matches a control sequence cut off before its final byte, which
// is what a plain-text cut through a styled line leaves behind.
var cutEscape = regexp.MustCompile(`\x1b\[[0-9;:?]*([ \x1b\n]|$)`)

// assertBlockShape fails unless block is exactly rows lines, none wider than
// width cells and none holding a cut-short escape sequence.
func assertBlockShape(t *testing.T, name, block string, width, rows int) {
	t.Helper()
	lines := strings.Split(block, "\n")
	if len(lines) != rows {
		t.Fatalf("%s: %d lines, want %d:\n%s", name, len(lines), rows, ansi.Strip(block))
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("%s: line %d is %d cells, want <= %d: %q", name, i+1, got, width, line)
		}
	}
	if cutEscape.MatchString(block) {
		t.Fatalf("%s: escape sequence cut short: %q", name, block)
	}
}

func TestFitStyledLinesCutsBetweenEscapes(t *testing.T) {
	styled := lipgloss.NewStyle().Foreground(lipgloss.Color("#FF6B9D")).Background(lipgloss.Color("#16121E")).Render("hello")
	got := FitStyledLines([]string{styled, "ab"}, 3, 3)
	assertBlockShape(t, "FitStyledLines", strings.Join(got, "\n"), 3, 3)
	for i, want := range []string{"hel", "ab ", "   "} {
		if plain := ansi.Strip(got[i]); plain != want {
			t.Fatalf("row %d = %q, want %q", i, plain, want)
		}
	}
	if !strings.HasSuffix(got[0], "\x1b[m") {
		t.Fatalf("row 0 = %q, want the style closed after the cut", got[0])
	}
	if got := FitStyledLines([]string{styled}, 10, 0); got != nil {
		t.Fatalf("FitStyledLines(height=0) = %#v, want nil", got)
	}
}

// TestFitStyledLinesMatchesPadPaneLinesOnPlainText keeps the two fits
// interchangeable where both apply, including a wide cluster at the edge.
func TestFitStyledLinesMatchesPadPaneLinesOnPlainText(t *testing.T) {
	lines := []string{"", "plain", "表表表", "a😀b", "x"}
	for _, width := range []int{-1, 0, 1, 2, 3, 5, 8} {
		got := FitStyledLines(lines, width, len(lines)+1)
		want := PadPaneLines(lines, width, len(lines)+1)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("width %d: FitStyledLines = %q, PadPaneLines = %q", width, got, want)
		}
	}
}

// TestExactSizeFallbacksClipRatherThanWrap gives each Lip Gloss fallback a
// line two cells too wide and one line too many: the result keeps its exact
// size, losing right-edge cells and the extra row instead of gaining rows.
func TestExactSizeFallbacksClipRatherThanWrap(t *testing.T) {
	style := testPaneStyle(12, 3, 1)
	contentWidth := style.Width - 2 - 2*style.Padding
	over := strings.Repeat("w", contentWidth+2)
	content := strings.Join([]string{over, "a", "b", "past the height"}, "\n")
	assertBlockShape(t, "RenderPaneBodyLipgloss", RenderPaneBodyLipgloss(content, style), style.Width, style.ContentHeight+1)

	width, height := 10, 3
	lines := []string{strings.Repeat("s", width+2), "a", "b", "past the height"}
	assertBlockShape(t, "RenderSplashCanvas", RenderSplashCanvas(width, height, "#0B0910", lines), width, height)
}
