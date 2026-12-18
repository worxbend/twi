package chrome

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// testSidebarInks is the claude preset's sidebar styles, with the page
// background as the pill text the way the shell derives it.
func testSidebarInks() (*SidebarInks, theme.Tokens) {
	palette := theme.Presets()["claude"]
	tokens := theme.For(palette)
	inks := NewSidebarInks(&tokens, palette.Background)
	return &inks, tokens
}

// backgroundSGR is the SGR parameters that set hex as the background, so a
// test can ask whether a styled row uses a fill at all.
func backgroundSGR(hex string) string {
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		panic(fmt.Sprintf("backgroundSGR(%q): %v", hex, err))
	}
	return fmt.Sprintf("48;2;%d;%d;%d", r, g, b)
}

// TestChannelDotMapsEveryConnectionState pins the sidebar's connection
// marks: a glyph per state, so the state reads without its color.
func TestChannelDotMapsEveryConnectionState(t *testing.T) {
	cases := []struct {
		status livechat.ConnectionStatus
		glyph  string
		kind   theme.Kind
	}{
		{livechat.ConnectionConnected, "●", theme.KindSuccess},
		{livechat.ConnectionConnecting, "◌", theme.KindWarning},
		{livechat.ConnectionReconnecting, "◌", theme.KindWarning},
		{livechat.ConnectionDisconnected, "✕", theme.KindError},
		{livechat.ConnectionFailed, "✕", theme.KindError},
		{livechat.ConnectionClosed, "✕", theme.KindError},
		{"", "◌", theme.KindNeutral},
		{"unheard-of", "◌", theme.KindNeutral},
	}
	inks, tokens := testSidebarInks()
	for _, tc := range cases {
		dot := channelDots[channelDotOf(tc.status)]
		if got := strings.TrimSpace(dot.glyph); got != tc.glyph || dot.kind != tc.kind {
			t.Errorf("%q: mark %q kind %v, want %q kind %v", tc.status, got, dot.kind, tc.glyph, tc.kind)
		}
		if termtext.Width(dot.glyph) != 3 {
			t.Errorf("%q: mark %q is %d cells, want 3", tc.status, dot.glyph, termtext.Width(dot.glyph))
		}
		line := inks.Line(SidebarRow{Name: "alpha", Status: tc.status}, 20)
		want := widget.StyledText(dot.glyph, tokens.KindText(tc.kind), tokens.Surface, false)
		if !strings.Contains(line, want) {
			t.Errorf("%q: row %q does not draw the mark in %s", tc.status, line, tokens.KindText(tc.kind))
		}
	}
}

// TestSidebarLineWidthSweep draws every kind of row at every width: the
// row is exactly the width, the close affordance takes the last two cells
// whenever the cursor row has them, and a name is whole or ends with "…".
func TestSidebarLineWidthSweep(t *testing.T) {
	inks, _ := testSidebarInks()
	rows := []SidebarRow{
		{Name: "alpha", Status: livechat.ConnectionConnected, Active: true},
		{Name: "alpha", Status: livechat.ConnectionConnected, Active: true, Cursor: true},
		{Name: "beta", Status: livechat.ConnectionFailed, Unread: 7, Filtered: true},
		{Name: "beta", Status: livechat.ConnectionFailed, Unread: 7, Filtered: true, Cursor: true},
		{Name: "averyveryverylongchannelname", Status: livechat.ConnectionReconnecting, Unread: 1234, Cursor: true},
		{Name: "視聴者チャンネル", Unread: 3},
	}
	for _, row := range rows {
		for width := -1; width <= 40; width++ {
			plain := ansi.Strip(inks.Line(row, width))
			if got := termtext.Width(plain); got != max(width, 0) {
				t.Fatalf("%+v at %d: %d cells, want %d (%q)", row, width, got, max(width, 0), plain)
			}
			// A failed channel's mark is a ✕ too, in the row's third cell.
			wantClose := row.Cursor && width >= 2
			crosses := 0
			if wantClose {
				crosses++
			}
			if end := width - 2*crosses; row.Status == livechat.ConnectionFailed && end >= 3 {
				crosses++
			}
			if wantClose && !strings.HasSuffix(plain, SidebarClose) || strings.Count(plain, "✕") != crosses {
				t.Fatalf("%+v at %d: want close affordance %v and %d ✕ (%q)", row, width, wantClose, crosses, plain)
			}
			_, name, found := strings.Cut(plain, "#")
			if !found {
				continue
			}
			name, _, _ = strings.Cut(strings.TrimSuffix(name, SidebarClose), " ")
			if name != row.Name && !strings.HasSuffix(name, widget.Ellipsis) {
				t.Fatalf("%+v at %d: name %q clipped without %q (%q)", row, width, name, widget.Ellipsis, plain)
			}
		}
	}
}

// TestSidebarLineStyles pins how each row reads: the active row has an
// accent edge, the selection fill and a bold name; other rows have no edge
// and body text on the surface; the cursor row is raised; the unread pill
// is the accent pill.
func TestSidebarLineStyles(t *testing.T) {
	inks, tokens := testSidebarInks()
	pillFG := theme.Presets()["claude"].Background

	active := inks.Line(SidebarRow{Name: "alpha", Status: livechat.ConnectionConnected, Active: true}, 22)
	for _, want := range []string{
		widget.StyledText(sidebarEdge, tokens.Accent, tokens.Selection, true),
		widget.StyledText("alpha", tokens.SelectionText, tokens.Selection, true),
	} {
		if !strings.Contains(active, want) {
			t.Errorf("active row %q is missing %q", active, want)
		}
	}
	if got := ansi.Strip(active); !strings.HasPrefix(got, "▌ ● #alpha") {
		t.Errorf("active row reads %q", got)
	}

	plain := inks.Line(SidebarRow{Name: "beta", Status: livechat.ConnectionConnected, Unread: 3}, 22)
	if strings.Contains(plain, sidebarEdge) || strings.Contains(plain, backgroundSGR(tokens.Selection)) {
		t.Errorf("inactive row %q carries the active edge or fill", plain)
	}
	for _, want := range []string{
		widget.StyledText("beta", tokens.Text, tokens.Surface, false),
		widget.StyledText(" 3 ", pillFG, tokens.Accent, true),
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("inactive row %q is missing %q", plain, want)
		}
	}
	if got := ansi.Strip(plain); got != "  ● #beta          3  " {
		t.Errorf("inactive row reads %q", got)
	}

	cursor := ansi.Strip(inks.Line(SidebarRow{Name: "beta", Status: livechat.ConnectionConnected, Unread: 3, Cursor: true}, 22))
	if cursor != "  ● #beta         3  ✕" {
		t.Errorf("cursor row reads %q", cursor)
	}
	quietFG, quietBG := inks.cursor.quiet.Colors()
	if raised := inks.Line(SidebarRow{Name: "beta", Cursor: true}, 22); quietBG != tokens.SurfaceHi || !strings.Contains(raised, widget.StyledText(SidebarClose, quietFG, quietBG, false)) {
		t.Errorf("cursor row %q is not raised onto SurfaceHi", raised)
	}

	if quiet := inks.Line(SidebarRow{Name: "beta"}, 22); strings.Contains(quiet, backgroundSGR(tokens.Accent)) {
		t.Errorf("row without unread messages draws a pill: %q", quiet)
	}
	if got := ansi.Strip(inks.Line(SidebarRow{Name: "beta", Unread: 150}, 22)); !strings.Contains(got, " 99+ ") {
		t.Errorf("150 unread reads %q, want a 99+ pill", got)
	}
}

// TestSidebarLineDropsTheFilterMarkThenThePill pins the order a narrow row
// gives up its extras: the filter mark before the name is cut, the unread
// pill before the name keeps fewer than sidebarNameMinCells.
func TestSidebarLineDropsTheFilterMarkThenThePill(t *testing.T) {
	inks, _ := testSidebarInks()
	row := SidebarRow{Name: "pixelforge", Unread: 3, Filtered: true}
	cases := []struct {
		width int
		want  string
	}{
		{24, "  ◌ #pixelforge   f  3  "},
		{20, "  ◌ #pixelforge  3  "},
		{16, "  ◌ #pixel…  3  "},
		{12, "  ◌ #pixelf…"},
	}
	for _, tc := range cases {
		got := ansi.Strip(inks.Line(row, tc.width))
		if got != termtext.Fit(tc.want, tc.width) {
			t.Errorf("width %d reads %q, want %q", tc.width, got, termtext.Fit(tc.want, tc.width))
		}
	}
}

// TestSidebarHintCutsItsDescriptionThenDrops pins the footer hint: muted,
// the keys bold, the description cut with "…", and nothing once the
// description would keep fewer than sidebarHintMinCells.
func TestSidebarHintCutsItsDescriptionThenDrops(t *testing.T) {
	inks, tokens := testSidebarInks()
	full := inks.Hint("space c", "open channel", 22)
	if got := ansi.Strip(full); got != " space c  open channel" {
		t.Fatalf("hint at 22 reads %q", got)
	}
	if want := widget.StyledText("space c", tokens.MutedText, tokens.Surface, true); !strings.Contains(full, want) {
		t.Fatalf("hint %q does not draw its keys bold and muted", full)
	}
	if got := ansi.Strip(inks.Hint("space c", "open channel", 16)); got != " space c  open… " {
		t.Fatalf("hint at 16 reads %q", got)
	}
	for _, width := range []int{14, 10, 1, 0, -1} {
		if got := inks.Hint("space c", "open channel", width); got != "" {
			t.Fatalf("hint at %d is %q, want none", width, got)
		}
	}
	if got := inks.Hint("", "open channel", 22); got != "" {
		t.Fatalf("hint without keys is %q, want none", got)
	}
}

// TestSidebarInksAreReadableOnEveryPreset holds the sidebar to the contrast
// floors on every built-in preset and a custom palette: text clears 4.5:1
// on its row (names, the filter mark, the unread pill, the footer hint),
// and a connection mark or the active edge clears 3:1.
func TestSidebarInksAreReadableOnEveryPreset(t *testing.T) {
	palettes := theme.Presets()
	palettes["custom"] = theme.Palette{
		Background: "#101820", Foreground: "#f2aa4c", Accent: "#2bae66", Muted: "#7a8b99", Border: "#3b4a59",
		Surface: "#18242f", Warning: "#e9c46a", Error: "#e76f51", Success: "#8ab17d",
	}
	for name, palette := range palettes {
		tokens := theme.For(palette)
		pillFG := theme.ContrastCorrectedForeground(palette.Background, palette.Accent, tokens.OnAccent)
		inks := NewSidebarInks(&tokens, pillFG)
		check := func(what string, ink widget.Ink, floor float64) {
			if fg, bg := ink.Colors(); theme.Contrast(fg, bg) < floor {
				t.Errorf("%s: %s %s on %s is %.2f:1, want %.1f", name, what, fg, bg, theme.Contrast(fg, bg), floor)
			}
		}
		for label, row := range map[string]sidebarRowInks{"plain": inks.plain, "cursor": inks.cursor, "active": inks.active} {
			check(label+" name", row.name, 4.5)
			check(label+" filter mark", row.quiet, 4.5)
			for index, dot := range row.dots {
				check(label+" mark "+channelDots[index].glyph, dot, markContrast)
			}
		}
		check("active edge", inks.active.edge, markContrast)
		check("unread pill", inks.pill, 4.5)
		check("hint keys", inks.hintKeys, 4.5)
		check("hint", inks.hint, 4.5)
	}
}
