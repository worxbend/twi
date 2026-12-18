package widget

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// joinColumnsClusters are the visible pieces the equivalence test builds
// lines from: narrow ASCII, wide CJK and wide emoji, including a ZWJ
// sequence, a flag and a skin tone that are one cluster each.
var joinColumnsClusters = []string{"a", "Z", "7", " ", "-", "表", "視", "😀", "👨‍👩‍👧", "🇺🇦", "👍🏽"}

// exactWidthBlock builds height lines that are each exactly width cells,
// styled in random SGR runs, the way the layout hands columns to JoinColumns.
func exactWidthBlock(rng *rand.Rand, width, height int) string {
	lines := make([]string, height)
	for i := range lines {
		var line strings.Builder
		used := 0
		for used < width {
			var run strings.Builder
			for range 1 + rng.IntN(4) {
				cluster := joinColumnsClusters[rng.IntN(len(joinColumnsClusters))]
				if used+ansi.StringWidth(run.String()+cluster) > width {
					break
				}
				run.WriteString(cluster)
			}
			if run.Len() == 0 {
				run.WriteString(" ") // a wide cluster would cross the edge
			}
			used += ansi.StringWidth(run.String())
			style := lipgloss.NewStyle().
				Foreground(lipgloss.Color(fmt.Sprintf("#%06X", rng.IntN(1<<24)))).
				Background(lipgloss.Color(fmt.Sprintf("#%06X", rng.IntN(1<<24)))).
				Bold(rng.IntN(2) == 0)
			line.WriteString(style.Render(run.String()))
		}
		lines[i] = line.String()
	}
	return strings.Join(lines, "\n")
}

func TestJoinColumnsMatchesJoinHorizontalForExactBlocks(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 2026))
	for height := 1; height <= 40; height++ {
		for range 3 {
			leftWidth, rightWidth := rng.IntN(24), rng.IntN(24)
			left := exactWidthBlock(rng, leftWidth, height)
			right := exactWidthBlock(rng, rightWidth, height)
			got := JoinColumns(left, right)
			if want := lipgloss.JoinHorizontal(lipgloss.Top, left, right); got != want {
				t.Fatalf("height %d, widths %d+%d:\n got %q\nwant %q", height, leftWidth, rightWidth, got, want)
			}
			assertBlockShape(t, "JoinColumns", got, leftWidth+rightWidth, height)
			for i, line := range strings.Split(got, "\n") {
				if w := ansi.StringWidth(line); w != leftWidth+rightWidth {
					t.Fatalf("height %d: line %d is %d cells, want exactly %d", height, i+1, w, leftWidth+rightWidth)
				}
			}
		}
	}
}

// TestJoinColumnsFallsBackForUnequalHeights pads the shorter block, which a
// line zip cannot do, by leaving blocks of different heights to Lip Gloss.
func TestJoinColumnsFallsBackForUnequalHeights(t *testing.T) {
	cases := []struct{ left, right, want string }{
		{left: "ab\ncd\nef", right: "X", want: "abX\ncd \nef "},
		{left: "a", right: "XY\nZW", want: "aXY\n ZW"},
		{left: "", right: "X\nY", want: "X\nY"},
	}
	for _, tc := range cases {
		got := JoinColumns(tc.left, tc.right)
		if want := lipgloss.JoinHorizontal(lipgloss.Top, tc.left, tc.right); got != want {
			t.Fatalf("JoinColumns(%q, %q) = %q, JoinHorizontal = %q", tc.left, tc.right, got, want)
		}
		if got != tc.want {
			t.Fatalf("JoinColumns(%q, %q) = %q, want %q", tc.left, tc.right, got, tc.want)
		}
	}
}
