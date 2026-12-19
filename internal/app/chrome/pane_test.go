package chrome

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func testPaneStyle(width, height, padding int) PaneBodyStyle {
	return PaneBodyStyle{
		Width: width, ContentHeight: height, Padding: padding,
		FG: "#F2EDE4", Surface: "#16121E", CanvasBG: "#0B0910",
		RailColor: "#FF6B9D", FrameColor: "#3A3346",
	}
}

func TestRenderPaneBodyFastRejectsImpossibleFrames(t *testing.T) {
	cases := []struct {
		name  string
		style PaneBodyStyle
	}{
		{"negative padding", testPaneStyle(4, 1, -3)},
		{"no inner width", testPaneStyle(2, 1, 0)},
		{"negative width", testPaneStyle(-6, 1, -5)},
		{"padding eats the content", testPaneStyle(8, 1, 3)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := strings.Repeat("x", max(tc.style.Width-2-2*tc.style.Padding, 0))
			if got, ok := RenderPaneBodyFast(content, tc.style); ok || got != "" {
				t.Fatalf("RenderPaneBodyFast = (%q, %v), want (\"\", false)", got, ok)
			}
		})
	}
}

func TestRenderPaneBodyFastEmptyLinesMatchLipgloss(t *testing.T) {
	for _, padding := range []int{0, 1, 2} {
		width := 16
		full := strings.Repeat("x", width-2-2*padding)
		for _, content := range []string{"", "\n", full + "\n\n" + full, "\n" + full, full + "\n"} {
			height := strings.Count(content, "\n") + 1
			name := fmt.Sprintf("padding %d %q", padding, content)
			style := testPaneStyle(width, height, padding)
			got, ok := RenderPaneBodyFast(content, style)
			if !ok {
				t.Fatalf("%s: fast path declined", name)
			}
			if want := RenderPaneBodyLipgloss(content, style); got != want {
				t.Fatalf("%s: fast path differs from Lip Gloss\ngot  %q\nwant %q", name, got, want)
			}
		}
	}
}

func TestRenderPaneBodyLipglossClipsRatherThanWraps(t *testing.T) {
	style := testPaneStyle(12, 3, 1)
	contentWidth := style.Width - 2 - 2*style.Padding
	over := strings.Repeat("w", contentWidth+2)
	content := strings.Join([]string{over, "a", "b", "past the height"}, "\n")
	rendered := RenderPaneBodyLipgloss(content, style)
	lines := strings.Split(rendered, "\n")
	if got, want := len(lines), style.ContentHeight+1; got != want {
		t.Fatalf("RenderPaneBodyLipgloss lines = %d, want %d", got, want)
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got != style.Width {
			t.Fatalf("RenderPaneBodyLipgloss line %d width = %d, want %d", i, got, style.Width)
		}
	}
}

// TestPaneIconsAreSingleCellGlyphs pins the pane title glyph set: one cell
// each, distinct, and from the Arrows, Mathematical Operators and Geometric
// Shapes blocks, which no terminal promotes to a two-cell emoji.
func TestPaneIconsAreSingleCellGlyphs(t *testing.T) {
	seen := map[string]PaneKind{}
	for _, kind := range []PaneKind{
		PaneChat, PaneChannels, PaneActivity, PaneStreamInfo, PaneMarkers,
		PaneThemes, PaneEmotes, PaneCategory, PaneInspect, PanePalette,
	} {
		icon := PaneIcon(kind)
		if got := termtext.Width(icon); got != 1 || len([]rune(icon)) != 1 {
			t.Fatalf("PaneIcon(%d) = %q width %d, want one single-cell rune", kind, icon, got)
		}
		if r := []rune(icon)[0]; r < 0x2190 || r > 0x25FF || (r > 0x22FF && r < 0x25A0) {
			t.Errorf("PaneIcon(%d) = %q (U+%04X), want Arrows, Mathematical Operators or Geometric Shapes", kind, icon, r)
		}
		if other, dup := seen[icon]; dup {
			t.Errorf("PaneIcon(%d) = %q, already used by %d", kind, icon, other)
		}
		seen[icon] = kind
	}
}

func TestPaneTitleLinePreservesResponsiveWidth(t *testing.T) {
	palette := theme.DefaultPalette()
	tok := theme.For(palette)
	for width := 1; width <= 60; width++ {
		for _, focused := range []bool{false, true} {
			line := PaneTitleLine(PaneTitle{
				Width:   width,
				Icon:    "🎮",
				Title:   "A deliberately long Unicode title · #δοκιμή",
				Rail:    palette.Success,
				Frame:   tok.Border,
				Canvas:  tok.Canvas,
				Accent:  palette.Accent,
				Focused: focused,
				Gradient: Gradient{
					Start: palette.Accent, End: PaneGradientEnd(palette, palette.Accent),
					Background: tok.Canvas, Bold: true,
				},
			})
			if got := lipgloss.Width(line); got != width {
				t.Fatalf("title width at width=%d focused=%v = %d, want %d: %q", width, focused, got, width, ansi.Strip(line))
			}
		}
	}
}
