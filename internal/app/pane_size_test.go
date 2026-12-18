package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
)

func paneTestHarness(t *testing.T, width, height int) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, &appFakeClock{now: time.Now()})
	h.resize(width, height)
	return h
}

// paneKey types r as a single key press.
func paneKey(h *shellHarness, r rune) {
	h.t.Helper()
	h.typeText(string(r))
}

// leaderPress presses space, the leader key, and then r.
func leaderPress(h *shellHarness, r rune) {
	h.t.Helper()
	h.press(tea.KeyPressMsg{Code: tea.KeySpace})
	paneKey(h, r)
}

// TestResizeMovesWidthBetweenChatAndActivity is the core of the feature: the
// two panes share a fixed budget, so every cell one gains the other loses.
func TestResizeMovesWidthBetweenChatAndActivity(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	before := harnessLayout(h)
	if before.activityWidth == 0 {
		t.Fatal("test setup: activity column is not visible at 150 columns")
	}

	paneKey(h, '>')
	got := harnessLayout(h)
	if got.activityWidth != before.activityWidth+paneResizeStep {
		t.Fatalf("activity width = %d, want %d", got.activityWidth, before.activityWidth+paneResizeStep)
	}
	if got.chatWidth != before.chatWidth-paneResizeStep {
		t.Fatalf("chat width = %d, want %d; chat must absorb the difference", got.chatWidth, before.chatWidth-paneResizeStep)
	}

	paneKey(h, '<')
	if got := harnessLayout(h); got.activityWidth != before.activityWidth || got.chatWidth != before.chatWidth {
		t.Fatalf("after > then <, layout = (chat %d, activity %d), want the original (chat %d, activity %d)",
			got.chatWidth, got.activityWidth, before.chatWidth, before.activityWidth)
	}
}

// columnsTotal is every column the layout hands out across the chat row:
// the panes and the gutters between them.
func columnsTotal(layout shellLayout) int {
	return layout.sidebarWidth + layout.chatWidth + layout.activityWidth + layout.gutter*layout.sideColumns()
}

// TestResizeTotalWidthIsConserved guards the invariant that matters most: no
// sequence of resizes may lose or invent terminal columns.
func TestResizeTotalWidthIsConserved(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	for _, key := range []rune{'>', '>', '>', '<', '>', '<', '<', '<', '<', '>', '='} {
		paneKey(h, key)
		layout := harnessLayout(h)
		if total := columnsTotal(layout); total != layout.width {
			t.Fatalf("after %q: sidebar %d + chat %d + activity %d + gutters = %d, want %d",
				key, layout.sidebarWidth, layout.chatWidth, layout.activityWidth, total, layout.width)
		}
	}
}

// TestResetRestoresAutomaticWidths keeps "=" meaningful: it must return the
// panes to sizing themselves, not to whatever they happened to be.
func TestResetRestoresAutomaticWidths(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	original := harnessLayout(h)

	for range 3 {
		paneKey(h, '>')
	}
	if harnessLayout(h).activityWidth == original.activityWidth {
		t.Fatal("test setup: resizing did not change the activity width")
	}

	paneKey(h, '=')
	if got := harnessLayout(h); got.activityWidth != original.activityWidth || got.chatWidth != original.chatWidth {
		t.Fatalf("after =, layout = (chat %d, activity %d), want the automatic (chat %d, activity %d)",
			got.chatWidth, got.activityWidth, original.chatWidth, original.activityWidth)
	}
	if h.m.panes.activityWidthOverride != 0 || h.m.panes.sidebarWidthOverride != 0 {
		t.Fatal("= left an override in place, so the panes would not resize with the terminal")
	}
}

// TestResizeStopsBeforeStarvingChat is the guard that keeps the feature from
// producing an unusable layout: chat is the pane the app exists to show.
func TestResizeStopsBeforeStarvingChat(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	for range 60 {
		paneKey(h, '>')
	}
	layout := harnessLayout(h)
	if layout.chatWidth < widget.MinChatWidthAfterPanes {
		t.Fatalf("chat width = %d after repeated widening of activity, want >= %d",
			layout.chatWidth, widget.MinChatWidthAfterPanes)
	}
	if layout.activityWidth > activityMaxSize {
		t.Fatalf("activity width = %d, want <= %d", layout.activityWidth, activityMaxSize)
	}
}

func TestResizeStopsAtTheActivityMinimum(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	for range 60 {
		paneKey(h, '<')
	}
	if got := harnessLayout(h).activityWidth; got != activityMinSize {
		t.Fatalf("activity width = %d after repeated narrowing, want the floor %d", got, activityMinSize)
	}
}

// TestSidebarResizesOnlyWhenFocused pins the routing rule: the same two keys
// act on whichever side pane the user is looking at.
func TestSidebarResizesOnlyWhenFocused(t *testing.T) {
	// Both presses start from the same setup, so each sees only its own key.
	chatFocused := paneTestHarness(t, 150, 40)
	sidebarFocused := paneTestHarness(t, 150, 40)
	before := harnessLayout(chatFocused)

	paneKey(chatFocused, '>')
	if got := harnessLayout(chatFocused); got.sidebarWidth != before.sidebarWidth {
		t.Fatalf("sidebar width changed to %d from chat focus, want %d untouched", got.sidebarWidth, before.sidebarWidth)
	}

	focusSidebarByKey(sidebarFocused)
	paneKey(sidebarFocused, '>')
	got := harnessLayout(sidebarFocused)
	if got.sidebarWidth != before.sidebarWidth+paneResizeStep {
		t.Fatalf("sidebar width = %d with the sidebar focused, want %d", got.sidebarWidth, before.sidebarWidth+paneResizeStep)
	}
	if got.activityWidth != before.activityWidth {
		t.Fatalf("activity width changed to %d while resizing the sidebar, want %d", got.activityWidth, before.activityWidth)
	}
}

func TestToggleActivityHidesAndRestoresTheColumn(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	original := harnessLayout(h)
	if original.activityWidth == 0 {
		t.Fatal("test setup: activity column is not visible")
	}

	leaderPress(h, leaderActivityRune)
	got := harnessLayout(h)
	if got.activityWidth != 0 {
		t.Fatalf("activity width = %d after space+a, want 0", got.activityWidth)
	}
	if want := original.chatWidth + original.activityWidth + original.gutter; got.chatWidth != want {
		t.Fatalf("chat width = %d, want %d; chat should reclaim the whole column and its gutter",
			got.chatWidth, want)
	}

	leaderPress(h, leaderActivityRune)
	if got := harnessLayout(h); got.activityWidth != original.activityWidth {
		t.Fatalf("activity width = %d after toggling back, want %d", got.activityWidth, original.activityWidth)
	}
}

// TestToggleActivityShowsItBelowTheAutoThreshold covers the point of an
// explicit toggle: asking for the column on a terminal that would not have
// offered it should work.
func TestToggleActivityShowsItBelowTheAutoThreshold(t *testing.T) {
	h := paneTestHarness(t, 90, 40)
	if got := harnessLayout(h).activityWidth; got != 0 {
		t.Fatalf("test setup: activity width = %d at 90 columns, want it hidden by default", got)
	}

	leaderPress(h, leaderActivityRune)
	if got := harnessLayout(h).activityWidth; got == 0 {
		t.Fatal("space+a did not show the activity column on a terminal wide enough to afford it")
	}
	if got := harnessLayout(h).chatWidth; got < widget.MinChatWidthAfterPanes {
		t.Fatalf("chat width = %d after showing activity, want >= %d", got, widget.MinChatWidthAfterPanes)
	}
}

// TestToggleActivityCannotShowItOnANarrowTerminal keeps an explicit request
// from producing a layout with no room for chat.
func TestToggleActivityCannotShowItOnANarrowTerminal(t *testing.T) {
	h := paneTestHarness(t, 44, 20)
	leaderPress(h, leaderActivityRune)
	if got := harnessLayout(h).activityWidth; got != 0 {
		t.Fatalf("activity width = %d at 44 columns, want 0; there is no room for it", got)
	}
}

// TestHiddenActivityStaysHiddenAcrossResize pins the toggle as a standing
// choice rather than a one-off, matching how the sidebar behaves.
func TestHiddenActivityStaysHiddenAcrossResize(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	leaderPress(h, leaderActivityRune)
	h.resize(180, 50)
	if got := harnessLayout(h).activityWidth; got != 0 {
		t.Fatalf("activity width = %d after widening the terminal, want it to stay hidden", got)
	}
}

func TestConfiguredPaneWidthsApply(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	cfg.UI.SidebarWidth = 30
	cfg.UI.ActivityWidth = 40
	h := newMockHarness(t, "alpha", cfg, &appFakeClock{now: time.Now()})
	h.resize(160, 40)

	layout := harnessLayout(h)
	if layout.sidebarWidth != 30 {
		t.Errorf("sidebar width = %d, want the configured 30", layout.sidebarWidth)
	}
	if layout.activityWidth != 40 {
		t.Errorf("activity width = %d, want the configured 40", layout.activityWidth)
	}
	if total := columnsTotal(layout); total != layout.width {
		t.Errorf("widths and gutters sum to %d, want %d", total, layout.width)
	}
}

// TestConfiguredPaneWidthsAreClampedNotHonoredBlindly covers a config asking
// for more than the terminal can give: it must degrade, not produce a layout
// with no chat in it.
func TestConfiguredPaneWidthsAreClampedNotHonoredBlindly(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.ActivityWidth = 500
	h := newMockHarness(t, "alpha", cfg, &appFakeClock{now: time.Now()})
	h.resize(120, 40)

	layout := harnessLayout(h)
	if layout.chatWidth < widget.MinChatWidthAfterPanes {
		t.Fatalf("chat width = %d with an oversized configured activity column, want >= %d",
			layout.chatWidth, widget.MinChatWidthAfterPanes)
	}
	if layout.activityWidth > activityMaxSize {
		t.Fatalf("activity width = %d, want <= %d", layout.activityWidth, activityMaxSize)
	}
}

// TestResizedPaneRendersAtItsWidth closes the loop from layout to output.
func TestResizedPaneRendersAtItsWidth(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	for range 3 {
		paneKey(h, '>')
	}
	layout := harnessLayout(h)
	rendered := activityLogView(h.m, layout)
	if rendered == "" {
		t.Fatal("activity pane rendered empty after a resize")
	}
	// Measured in display cells, not runes: the pane title carries a wide
	// emoji that occupies two columns.
	for i, line := range strings.Split(rendered, "\n") {
		if got := lipgloss.Width(line); got != layout.activityWidth {
			t.Fatalf("activity row %d is %d cells wide, want %d: %q",
				i, got, layout.activityWidth, ansi.Strip(line))
		}
	}
}

// TestHiddenActivityRendersNothing keeps the hidden pane from leaving a gap.
func TestHiddenActivityRendersNothing(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	leaderPress(h, leaderActivityRune)
	layout := harnessLayout(h)
	if got := activityLogView(h.m, layout); got != "" {
		t.Fatalf("hidden activity pane rendered %q, want empty", got)
	}
	view := h.view()
	if strings.Contains(view, "Activity ·") {
		t.Fatal("hidden activity pane still shows its title in the full view")
	}
}

// TestResizeKeysDoNothingWithoutAPane keeps the keys inert rather than
// stashing an override that would surprise the user when the pane appears.
func TestResizeKeysDoNothingWithoutAPane(t *testing.T) {
	h := paneTestHarness(t, 60, 20)
	if harnessLayout(h).activityWidth != 0 {
		t.Fatal("test setup: expected no activity column at 60 columns")
	}
	paneKey(h, '>')
	if got := h.m.panes.activityWidthOverride; got != 0 {
		t.Fatalf("activityWidthOverride = %d with no visible pane, want 0", got)
	}
}

// TestResizeKeysReachTheComposerAsText keeps the new bindings from stealing
// characters people actually type.
func TestResizeKeysReachTheComposerAsText(t *testing.T) {
	h := paneTestHarness(t, 150, 40)
	focusComposerByKey(h)
	for _, r := range "a < b > c = d" {
		paneKey(h, r)
	}
	if got, want := h.composer(), "a < b > c = d"; got != want {
		t.Fatalf("composerText = %q, want %q; resize keys must not be swallowed while composing", got, want)
	}
}
