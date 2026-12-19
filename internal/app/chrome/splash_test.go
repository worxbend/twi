package chrome

import (
	"regexp"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/theme"
)

var cutEscape = regexp.MustCompile(`\x1b\[[0-9;:?]*([ \x1b\n]|$)`)

// TestExactSizeFallbacksClipRatherThanWrap gives RenderSplashCanvas a line
// two cells too wide and one line too many: the result keeps its exact size,
// losing right-edge cells and the extra row instead of gaining rows.
func TestExactSizeFallbacksClipRatherThanWrap(t *testing.T) {
	width, height := 10, 3
	lines := []string{strings.Repeat("s", width+2), "a", "b", "past the height"}
	block := RenderSplashCanvas(width, height, "#0B0910", lines)
	rows := strings.Split(block, "\n")
	if len(rows) != height {
		t.Fatalf("RenderSplashCanvas: %d lines, want %d:\n%s", len(rows), height, ansi.Strip(block))
	}
	for i, line := range rows {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("RenderSplashCanvas: line %d is %d cells, want <= %d: %q", i+1, got, width, line)
		}
	}
	if cutEscape.MatchString(block) {
		t.Fatalf("RenderSplashCanvas: escape sequence cut short: %q", block)
	}
}

func TestProgressBarWidthAndFillStates(t *testing.T) {
	palette := theme.DefaultPalette()
	tok := theme.For(palette)
	for _, fraction := range []float64{0, 0.37, 0.5, 1} {
		bar := ProgressBar(ProgressBarSpec{Palette: palette, Tokens: tok, Width: 16, Fraction: fraction, Background: palette.Background})
		if got := lipgloss.Width(bar); got != 16 {
			t.Fatalf("ProgressBar(%v) width = %d, want 16: %q", fraction, got, bar)
		}
	}
	empty := ProgressBar(ProgressBarSpec{Palette: palette, Tokens: tok, Width: 16, Fraction: 0, Background: palette.Background})
	full := ProgressBar(ProgressBarSpec{Palette: palette, Tokens: tok, Width: 16, Fraction: 1, Background: palette.Background})
	if strings.Contains(empty, ProgressFullGlyph) {
		t.Fatalf("empty progress bar drew a fill cell: %q", empty)
	}
	if count := strings.Count(full, ProgressFullGlyph); count != 16 {
		t.Fatalf("full progress bar fill cells = %d, want 16: %q", count, full)
	}
}

func TestProgressBarAdvancesInSubCellSteps(t *testing.T) {
	palette := theme.DefaultPalette()
	tok := theme.For(palette)
	bar := ProgressBar(ProgressBarSpec{Palette: palette, Tokens: tok, Width: 16, Fraction: 1.0 / 32, Background: palette.Background})
	if strings.Contains(bar, ProgressFullGlyph) {
		t.Fatalf("sub-cell progress drew a full cell: %q", bar)
	}
	partial := false
	for _, glyph := range ProgressBarGlyphs {
		if strings.Contains(bar, glyph) {
			partial = true
			break
		}
	}
	if !partial {
		t.Fatalf("sub-cell progress drew no partial glyph: %q", bar)
	}
}
