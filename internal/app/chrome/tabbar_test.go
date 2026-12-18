package chrome

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/theme"
)

var testTabLabels = []string{"Chat", "Stream Info", "Misc"}

func renderTabs(bar TabBar, width int) string {
	return ansi.Strip(RenderTabBar(bar, LayoutTabBar(bar, width), theme.For(theme.DefaultPalette()), "#000000"))
}

// TestTabBarDegradesInsteadOfClipping walks a tab bar from wide to one cell:
// labels collapse to numbers, the chip drops the user, the inactive tabs
// go, the channel is cut with the ellipsis, and the chip goes last. Every
// width is exact and no pill is ever clipped.
func TestTabBarDegradesInsteadOfClipping(t *testing.T) {
	bar := TabBar{Labels: testTabLabels, Active: 1, User: "@viewer", Channel: "#pixelforge"}
	cases := []struct {
		width int
		want  string
	}{
		{80, " 1 Chat   2 Stream Info   3 Misc " + strings.Repeat(" ", 24) + " @viewer · #pixelforge "},
		{57, " 1 Chat   2 Stream Info   3 Misc " + " " + " @viewer · #pixelforge "},
		{56, " 1   2   3 " + strings.Repeat(" ", 22) + " @viewer · #pixelforge "},
		{35, " 1   2   3 " + " " + " @viewer · #pixelforge "},
		{34, " 1   2   3 " + strings.Repeat(" ", 10) + " #pixelforge "},
		{25, " 1   2   3 " + " " + " #pixelforge "},
		{24, " 2 " + strings.Repeat(" ", 8) + " #pixelforge "},
		{17, " 2 " + " " + " #pixelforge "},
		{16, " 2 " + " " + " #pixelfor… "},
		{9, " 2 " + " " + " #p… "},
		{8, " 2 " + strings.Repeat(" ", 5)},
		{3, " 2 "},
		{2, "  "},
	}
	for _, c := range cases {
		if got := renderTabs(bar, c.width); got != c.want {
			t.Errorf("width %d:\n got %q\nwant %q", c.width, got, c.want)
		}
	}
	for width := 1; width <= 120; width++ {
		line := RenderTabBar(bar, LayoutTabBar(bar, width), theme.For(theme.DefaultPalette()), "#000000")
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf("width %d: tab bar is %d cells", width, got)
		}
		if strings.Contains(ansi.Strip(line), "*") {
			t.Fatalf("width %d: tab bar still draws the * marker", width)
		}
	}
}

func TestTabBarWithoutIdentityKeepsEveryTab(t *testing.T) {
	bar := TabBar{Labels: testTabLabels}
	if got, want := renderTabs(bar, 33), " 1 Chat   2 Stream Info   3 Misc "; got != want {
		t.Fatalf("width 33 = %q, want %q", got, want)
	}
	if got, want := renderTabs(bar, 11), " 1   2   3 "; got != want {
		t.Fatalf("width 11 = %q, want %q", got, want)
	}
}

func TestTabStripTabAtMatchesDrawnPills(t *testing.T) {
	bar := TabBar{Labels: testTabLabels, Active: 0, Channel: "#alpha"}
	full := LayoutTabBar(bar, 80)
	for x, want := range map[int]int{0: 0, 2: 0, 7: 0, 9: 1, 12: 1, 23: 1, 25: 2, 32: 2} {
		if got, ok := full.TabAt(x); !ok || got != want {
			t.Errorf("full TabAt(%d) = %d, %v; want %d", x, got, ok, want)
		}
	}
	for _, gap := range []int{8, 24, 33, 79} {
		if got, ok := full.TabAt(gap); ok {
			t.Errorf("full TabAt(%d) = %d, want no tab between pills or on the chip", gap, got)
		}
	}
	compact := LayoutTabBar(bar, 20)
	for x, want := range map[int]int{1: 0, 5: 1, 8: 2} {
		if got, ok := compact.TabAt(x); !ok || got != want {
			t.Errorf("compact TabAt(%d) = %d, %v; want %d", x, got, ok, want)
		}
	}
}
