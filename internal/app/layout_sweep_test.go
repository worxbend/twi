package app

import (
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/chrome"
)

// brokenCSI matches a control sequence cut off before its final byte: the
// parameters run into a space, another escape, a line break or the end of
// the frame. A plain-text cut through a styled line leaves exactly that,
// and the terminal then eats the cells that follow as part of the sequence.
var brokenCSI = regexp.MustCompile(`\x1b\[[0-9;:?]*([ \x1b\n]|$)`)

// sweepWidths and sweepHeights are the window sizes TestViewShapeSweep
// draws every surface at: the degenerate sizes a terminal can report while
// it is being resized, every size too small for the full chrome, and a few
// ordinary and oversized windows.
var (
	sweepWidths  = []int{-3, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 16, 20, 24, 32, 40, 48, 80, 120, 240}
	sweepHeights = []int{-2, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 20, 24, 45, 80, 200}
)

// sweepSurface is one screen of the shell: the keys that reach it from the
// populated chat, and how to tell they did.
type sweepSurface struct {
	name    string
	keys    []tea.KeyPressMsg
	reached func(h *shellHarness) bool
}

func sweepSurfaces() []sweepSurface {
	overlay := func(kind overlayKind) func(*shellHarness) bool {
		return func(h *shellHarness) bool { return h.overlayOpen(kind) }
	}
	shows := func(text string) func(*shellHarness) bool {
		return func(h *shellHarness) bool { return strings.Contains(h.view(), text) }
	}
	activeTab := func(label string) func(*shellHarness) bool {
		return func(h *shellHarness) bool { return harnessShowsActiveTab(h, label) }
	}
	return []sweepSurface{
		{name: "default", reached: shows("Message #pixelforge")},
		{name: "reply", keys: []tea.KeyPressMsg{{Text: "r"}}, reached: func(h *shellHarness) bool { return h.reply() != nil }},
		{name: "palette", keys: []tea.KeyPressMsg{{Code: 'p', Mod: tea.ModCtrl}}, reached: overlay(overlayPalette)},
		{name: "inspect", keys: []tea.KeyPressMsg{{Text: "k"}, {Text: "K"}}, reached: overlay(overlayInspect)},
		{name: "theme", keys: []tea.KeyPressMsg{{Code: 't', Mod: tea.ModCtrl}}, reached: overlay(overlayTheme)},
		{name: "emotes", keys: []tea.KeyPressMsg{{Code: 'e', Mod: tea.ModCtrl}}, reached: overlay(overlayEmotes)},
		{name: "channels", keys: []tea.KeyPressMsg{{Code: tea.KeySpace}, {Text: "c"}}, reached: overlay(overlayChannels)},
		{name: "help", keys: []tea.KeyPressMsg{{Text: "?"}}, reached: shows("space c open channel")},
		{
			name:    "composer",
			keys:    []tea.KeyPressMsg{{Code: tea.KeyTab}, {Text: "hello 😀 表 world with a long draft that wraps"}},
			reached: func(h *shellHarness) bool { return strings.HasSuffix(h.composer(), "that wraps") },
		},
		{
			name: "composer-mid-cursor",
			keys: []tea.KeyPressMsg{
				{Code: tea.KeyTab},
				{Text: "hello 日本語 \U0001F468\u200D\U0001F469\u200D\U0001F467 world"},
				{Code: tea.KeyLeft}, {Code: tea.KeyLeft}, {Code: tea.KeyLeft},
				{Code: tea.KeyLeft}, {Code: tea.KeyLeft}, {Code: tea.KeyLeft}, {Code: tea.KeyLeft},
			},
			reached: func(h *shellHarness) bool { return strings.HasSuffix(h.composer(), "world") },
		},
		{name: "stream-info", keys: []tea.KeyPressMsg{{Code: '2', Mod: tea.ModAlt}}, reached: activeTab(" 2 Stream Info ")},
		{name: "misc", keys: []tea.KeyPressMsg{{Code: '3', Mod: tea.ModAlt}}, reached: activeTab(" 3 Misc ")},
	}
}

// TestViewShapeSweep draws every surface at every sweep size and checks the
// frame contract: exactly max(height, 1) lines, none wider than
// max(width, 1) cells, the same bytes on a second draw, and no escape
// sequence cut short. Each surface has its own harness, so they run in
// parallel.
func TestViewShapeSweep(t *testing.T) {
	for _, layout := range []string{"inline", "grouped"} {
		for _, surface := range sweepSurfaces() {
			t.Run(layout+"/"+surface.name, func(t *testing.T) {
				t.Parallel()
				h := newScreenshotHarness(t, "claude", layout, 132, 30)
				h.press(surface.keys...)
				if !surface.reached(h) {
					t.Fatalf("keys %v did not reach %s:\n%s", surface.keys, surface.name, h.view())
				}
				var failures []string
				drawn := 0
				for _, width := range sweepWidths {
					for _, height := range sweepHeights {
						// The largest windows only add render volume, which
						// the race detector slows tenfold.
						if raceEnabled && (width > 120 || height > 45) {
							continue
						}
						drawn++
						if problem := frameShapeProblem(h, width, height, false); problem != "" {
							failures = append(failures, fmt.Sprintf("%dx%d: %s", width, height, problem))
						}
					}
				}
				reportShapeFailures(t, failures, drawn)
			})
		}
	}
}

// TestDashboardSweepDrawsExactWidthLines draws the dashboard with the
// channel sidebar and the activity column beside the chat, the columns
// widget.JoinColumns zips without measuring, from 1x1 to 218x70. Every line
// must be exactly the window's width, and so must every row before the
// canvas is painted: the paint fallback would pad a short row at its end,
// hiding a column one cell short that shifts the columns after it. Each
// width has its own harness, so the widths run in parallel.
func TestDashboardSweepDrawsExactWidthLines(t *testing.T) {
	var drawn, zipped atomic.Int64
	t.Run("width", func(t *testing.T) {
		for width := 1; width <= 220; width += 7 {
			if raceEnabled && width > 120 {
				break
			}
			t.Run(fmt.Sprint(width), func(t *testing.T) {
				t.Parallel()
				h := dashboardSweepHarness(t)
				var failures []string
				sizes := 0
				for height := 1; height <= 70; height += 3 {
					if raceEnabled && height > 45 {
						break
					}
					sizes++
					if problem := frameShapeProblem(h, width, height, true); problem != "" {
						failures = append(failures, fmt.Sprintf("%dx%d: %s", width, height, problem))
					}
					if problem := unpaintedRowsProblem(harnessDashboardRows(h), width, height); problem != "" {
						failures = append(failures, fmt.Sprintf("%dx%d before paint: %s", width, height, problem))
					}
					if layout := harnessLayout(h); layout.sidebarWidth > 0 && layout.activityWidth > 0 {
						zipped.Add(1)
					}
				}
				drawn.Add(int64(sizes))
				reportShapeFailures(t, failures, sizes)
			})
		}
	})
	if zipped.Load() == 0 {
		t.Fatalf("no size of %d showed both columns", drawn.Load())
	}
}

// dashboardSweepHarness is the 80x30 dashboard with the activity column
// asked for, which then stands beside the chat from 48 columns, not only
// from the automatic 100.
func dashboardSweepHarness(t *testing.T) *shellHarness {
	t.Helper()
	h := newScreenshotHarness(t, "claude", "inline", 80, 30)
	h.press(tea.KeyPressMsg{Code: tea.KeySpace}, tea.KeyPressMsg{Text: "a"})
	if layout := harnessLayout(h); layout.sidebarWidth == 0 || layout.activityWidth == 0 {
		t.Fatalf("80x30 sidebar is %d cells and activity %d, want both shown", layout.sidebarWidth, layout.activityWidth)
	}
	return h
}

// unpaintedRowsProblem describes the first way rows miss an exact width by
// height block, or returns "".
func unpaintedRowsProblem(rows string, width, height int) string {
	lines := strings.Split(rows, "\n")
	if len(lines) != height {
		return fmt.Sprintf("%d rows, want %d", len(lines), height)
	}
	for i, line := range lines {
		if got := ansi.StringWidth(line); got != width {
			return fmt.Sprintf("row %d is %d cells, want %d: %q", i+1, got, width, ansi.Strip(line))
		}
	}
	return ""
}

// reportShapeFailures fails the test with the first sizes that broke the
// frame contract, out of drawn sizes.
func reportShapeFailures(t *testing.T, failures []string, drawn int) {
	t.Helper()
	if len(failures) > 0 {
		const shown = 5
		t.Errorf("%d of %d sizes break the frame contract, first %d:\n%s",
			len(failures), drawn, min(shown, len(failures)),
			strings.Join(failures[:min(shown, len(failures))], "\n"))
	}
}

// frameShapeProblem resizes to width by height, draws twice and describes
// the first way the frame breaks the contract, or returns "". With exact,
// every line must be max(width, 1) cells, not merely fit in it.
func frameShapeProblem(h *shellHarness, width, height int, exact bool) (problem string) {
	defer func() {
		if r := recover(); r != nil {
			problem = fmt.Sprintf("panic: %v", r)
		}
	}()
	h.resize(width, height)
	raw := harnessDraw(h).Content
	if again := harnessDraw(h).Content; again != raw {
		return "a second draw differs from the first"
	}
	if loc := brokenCSI.FindStringIndex(raw); loc != nil {
		return fmt.Sprintf("escape sequence cut short: %q", raw[max(loc[0]-16, 0):loc[1]])
	}
	lines := strings.Split(ansi.Strip(raw), "\n")
	if want := max(height, 1); len(lines) != want {
		return fmt.Sprintf("%d lines, want %d", len(lines), want)
	}
	for i, line := range lines {
		if got, limit := ansi.StringWidth(line), max(width, 1); got > limit || (exact && got != limit) {
			return fmt.Sprintf("line %d is %d cells, want %d at most (exact %t): %q", i+1, got, limit, exact, line)
		}
	}
	return ""
}

// TestUnframedChatKeepsNewestMessage pins the size the sweep first caught
// cutting the chat inside an escape sequence: at 80x7 the chat is drawn
// without a frame, and its last row is the newest message.
func TestUnframedChatKeepsNewestMessage(t *testing.T) {
	h := newScreenshotHarness(t, "claude", "inline", 132, 30)
	h.resize(80, 7)
	messages := h.messages()
	newest := messages[len(messages)-1].Text
	if view := h.view(); !strings.Contains(view, newest) {
		t.Fatalf("80x7 frame lacks the newest message %q:\n%s", newest, view)
	}
	if raw := harnessDraw(h).Content; brokenCSI.MatchString(raw) {
		t.Fatalf("80x7 frame cuts an escape sequence short: %q", raw)
	}
}

// TestSplashKeepsItsHeightOneCellWide draws the splash in a one-cell
// column, where the bracketed boot meter is two cells and used to wrap into
// a row the terminal does not have.
func TestSplashKeepsItsHeightOneCellWide(t *testing.T) {
	for _, height := range []int{3, 4, 6} {
		model, start := splashTestModel(t, 1, height)
		view := splashViewAt(model, start.Add(chrome.SplashDuration/2))
		lines := strings.Split(ansi.Strip(view), "\n")
		if len(lines) != height {
			t.Fatalf("1x%d splash is %d lines, want %d:\n%s", height, len(lines), height, ansi.Strip(view))
		}
		for i, line := range lines {
			if got := ansi.StringWidth(line); got > 1 {
				t.Fatalf("1x%d splash line %d is %d cells, want <= 1: %q", height, i+1, got, line)
			}
		}
		if brokenCSI.MatchString(view) {
			t.Fatalf("1x%d splash cuts an escape sequence short: %q", height, view)
		}
	}
}
