package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
)

func TestClickTabBarSwitchesTabs(t *testing.T) {
	h := keymapHarness(t)
	if h.m.activeTab != tabChat {
		t.Fatalf("initial tab = %v, want chat", h.m.activeTab)
	}

	// The " 2 Stream Info " pill spans cells 9-23, after " 1 Chat " and a
	// one-cell gap.
	harnessLeftClick(h, 12, 0)
	if h.m.activeTab != tabStreamInfo {
		t.Fatalf("tab after clicking Stream Info = %v, want stream info", h.m.activeTab)
	}

	harnessLeftClick(h, 2, 0)
	if h.m.activeTab != tabChat {
		t.Fatalf("tab after clicking Chat = %v, want chat", h.m.activeTab)
	}
}

func TestClickSidebarCloseAffordanceClosesChannel(t *testing.T) {
	h := keymapHarness(t)
	layout := harnessLayout(h)
	if layout.sidebarWidth <= 0 {
		t.Fatal("test setup: sidebar not visible")
	}
	focusSidebarByKey(h)

	row := layout.tabBarHeight + layout.statusHeight + 1
	// Clicking the name switches; only the trailing glyph closes.
	harnessLeftClick(h, 3, row)
	if got := len(harnessChannelNames(h)); got != 2 {
		t.Fatalf("channels after clicking a name = %d, want 2", got)
	}

	harnessLeftClick(h, layout.sidebarWidth-2, row)
	if got := harnessChannelNames(h); len(got) != 1 || got[0] != "beta" {
		t.Fatalf("channels after clicking the close glyph = %#v, want [beta]", got)
	}
}

func TestClickOverlayRowRunsThatEntry(t *testing.T) {
	h := keymapHarness(t)
	leaderPress(h, leaderChannelPickerRune)
	layout := harnessLayout(h)
	if layout.overlay.height <= 0 {
		t.Fatal("test setup: channel picker not laid out")
	}

	entries := channelPickerEntries(h.m)
	if len(entries) < 2 {
		t.Fatalf("test setup: %d picker entries, want at least 2", len(entries))
	}
	// Row 0 of the overlay content is the header, so the second entry sits
	// two rows below the pane's top border.
	top := layout.tabBarHeight + layout.statusHeight + layout.chat.height
	harnessLeftClick(h, 4, top+3)
	if h.overlayOpen(overlayChannels) {
		t.Fatal("channelPicker.open after clicking an entry = true, want false")
	}
	if got, want := harnessActiveChannel(h), entries[1].login; got != want {
		t.Fatalf("active channel after clicking entry 1 = %q, want %q", got, want)
	}
}

// TestClickOverlayRowUnderAStatusRowRunsThatEntry covers FEAT-005's status
// row: while the follow list loads, the entries start one row lower, and a
// click must still land on the entry drawn under it.
func TestClickOverlayRowUnderAStatusRowRunsThatEntry(t *testing.T) {
	h := keymapHarness(t)
	leaderPress(h, leaderChannelPickerRune)
	h.m.overlays.channelPicker.loading = true
	layout := harnessLayout(h)
	entries := channelPickerEntries(h.m)
	if len(entries) < 2 {
		t.Fatalf("test setup: %d picker entries, want at least 2", len(entries))
	}
	// Border, header and status row, then the entries.
	top := layout.tabBarHeight + layout.statusHeight + layout.chat.height
	harnessLeftClick(h, 4, top+4)
	if got, want := harnessActiveChannel(h), entries[1].login; got != want {
		t.Fatalf("active channel after clicking entry 1 = %q, want %q", got, want)
	}
}

func TestWheelStillScrollsChatWithNoOverlayOpen(t *testing.T) {
	h := keymapHarness(t)
	harnessSeedSettled(h, numberedMockMessages("alpha", 40))
	layout := harnessLayout(h)

	harnessWheel(h, layout.sidebarWidth+2, layout.tabBarHeight+layout.statusHeight+1, tea.MouseWheelUp)
	if h.scroll() == 0 {
		t.Fatal("scrollOffset after a wheel-up over chat = 0, want scrolled")
	}
}

func newMouseEnabledHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	harnessSeedSettled(h, numberedMockMessages("alpha", 12))
	h.channel("beta").timeline.seedSettled(numberedMockMessages("beta", 3))
	h.resize(88, 16)
	return h
}

func TestMockShellMouseEventsWhenEnabled(t *testing.T) {
	t.Run("wheel scrolls chat", func(t *testing.T) {
		h := newMouseEnabledHarness(t)
		layout := harnessLayout(h)
		cmd := harnessWheel(h, layout.sidebarWidth+2, layout.tabBarHeight+layout.statusHeight+1, tea.MouseWheelUp)
		if cmd != nil {
			t.Fatalf("mouse wheel returned command %#v, want nil", cmd)
		}
		if h.scroll() == 0 {
			t.Fatal("mouse wheel up left scrollOffset at 0")
		}
		if !strings.Contains(h.view(), "message-08") {
			t.Fatalf("mouse-scrolled viewport missing older row:\n%s", h.view())
		}
	})

	t.Run("sidebar and composer clicks switch channel and focus", func(t *testing.T) {
		h := newMouseEnabledHarness(t)
		layout := harnessLayout(h)
		betaY := layout.tabBarHeight + layout.statusHeight + 2
		if cmd := harnessLeftClick(h, 2, betaY); cmd != nil {
			if msg := cmd(); msg != nil {
				t.Fatalf("channel click command produced %T, want nil or no-op", msg)
			}
		}
		if got, want := harnessActiveChannel(h), "beta"; got != want {
			t.Fatalf("active channel after sidebar click = %q, want %q", got, want)
		}
		// Clicking a channel also focuses the channel list, so the close
		// affordance appears and j/k keep working on the list.
		if got, want := h.focus(), focusSidebar; got != want {
			t.Fatalf("focus after sidebar click = %v, want %v", got, want)
		}
		if got, want := h.m.panes.sidebarSelected, 1; got != want {
			t.Fatalf("sidebar selection after click = %d, want %d", got, want)
		}

		composerY := layout.tabBarHeight + layout.statusHeight + layout.chat.height + 1
		harnessLeftClick(h, 10, composerY)
		if got, want := h.focus(), focusComposer; got != want {
			t.Fatalf("focus after composer click = %v, want %v", got, want)
		}
	})

	t.Run("clicking chat message selects reply target and focuses chat", func(t *testing.T) {
		h := newMouseEnabledHarness(t)
		focusComposerByKey(h)
		layout := harnessLayout(h)
		latestY := layout.tabBarHeight + layout.statusHeight + 1 + layout.chat.contentHeight - 1
		harnessLeftClick(h, layout.sidebarWidth+4, latestY)
		if got := harnessReplyTargetID(h); got != "mock-11" {
			t.Fatalf("replyTo after message click = %q, want mock-11", got)
		}
		if got, want := h.focus(), focusChat; got != want {
			t.Fatalf("focus after message click = %v, want %v", got, want)
		}
	})
}

func TestMockShellMouseEventsIgnoredWhenDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.UI.EnableMouse = false
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	harnessSeedSettled(h, numberedMockMessages("alpha", 12))
	h.resize(88, 12)
	layout := harnessLayout(h)

	events := []tea.MouseWheelMsg{
		{X: layout.sidebarWidth + 2, Y: layout.tabBarHeight + layout.statusHeight + 1, Button: tea.MouseWheelUp},
		{X: 2, Y: layout.tabBarHeight + layout.statusHeight + 3, Button: tea.MouseLeft},
		{X: 10, Y: layout.tabBarHeight + layout.statusHeight + layout.chat.height + 1, Button: tea.MouseLeft},
		{X: layout.sidebarWidth + 4, Y: layout.tabBarHeight + layout.statusHeight + 1, Button: tea.MouseLeft},
	}
	for _, event := range events {
		if cmd := h.send(event); cmd != nil {
			t.Fatalf("disabled mouse event returned command %#v, want nil", cmd)
		}
	}

	if got, want := harnessActiveChannel(h), "alpha"; got != want {
		t.Fatalf("active channel after disabled mouse events = %q, want %q", got, want)
	}
	if got := h.scroll(); got != 0 {
		t.Fatalf("scrollOffset after disabled mouse events = %d, want 0", got)
	}
	if got, want := h.focus(), focusChat; got != want {
		t.Fatalf("focus after disabled mouse events = %v, want %v", got, want)
	}
	if h.reply() != nil {
		t.Fatalf("replyTo after disabled mouse events = %#v, want nil", h.reply())
	}
}

func TestClickTabBarWithCompactFallback(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = true
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(20, 16)

	// At 20 columns the tab bar falls back to compact "*1 2 3" labels, where
	// tab 2's cell sits at X=5. The hit test must measure the drawn compact
	// run, not the full "1:Chat ..." labels the bar had no room for.
	harnessLeftClick(h, 5, 0)
	if h.m.activeTab != tabStreamInfo {
		t.Fatalf("tab after clicking compact tab 2 = %v, want stream info", h.m.activeTab)
	}

	harnessLeftClick(h, 8, 0)
	if h.m.activeTab != tabMarkers {
		t.Fatalf("tab after clicking compact tab 3 = %v, want misc", h.m.activeTab)
	}
}

func TestOverlayClickIndexReplaysTheRenderedWindow(t *testing.T) {
	framed := paneGeometry{height: 7, framed: true, contentHeight: 5}
	tests := []struct {
		name               string
		pane               paneGeometry
		y, selected, count int
		// status adds a status row under the header.
		status        bool
		index         int
		inside, valid bool
	}{
		{name: "above the pane", pane: framed, y: 9, count: 10},
		{name: "header row", pane: framed, y: 11, count: 10},
		{name: "first entry", pane: framed, y: 12, count: 10, inside: true, valid: true},
		{name: "scrolled window", pane: framed, y: 14, selected: 8, count: 10, index: 8, inside: true, valid: true},
		{name: "blank row below the entries", pane: framed, y: 15, count: 2, index: 3, inside: true},
		{name: "unframed pane", pane: paneGeometry{height: 5, contentHeight: 5}, y: 11, count: 10, inside: true, valid: true},
		{name: "status row", pane: framed, y: 12, count: 10, status: true},
		{name: "first entry under a status row", pane: framed, y: 13, count: 10, status: true, inside: true, valid: true},
		{name: "scrolled window under a status row", pane: framed, y: 14, selected: 8, count: 10, status: true, index: 8, inside: true, valid: true},
	}
	for _, test := range tests {
		list := overlayList{FilterList: &widget.FilterList{Selected: test.selected}, count: test.count, headerRows: 1}
		if test.status {
			list.headerRows = 2
		}
		index, inside, valid := overlayClickIndex(tea.Mouse{Y: test.y}, 10, test.pane, list)
		if inside != test.inside || valid != test.valid || (valid && index != test.index) {
			t.Errorf("%s: got (%d, %v, %v), want (%d, %v, %v)", test.name, index, inside, valid, test.index, test.inside, test.valid)
		}
	}
}

// TestChatRegionStartsPastTheGutter: from paneGutterMinWidth a blank column
// stands between the panes, and the mouse hit test reads the same layout the
// renderer draws: the chat frame's corner is the first chat cell, the gutter
// left of it is not chat.
func TestChatRegionStartsPastTheGutter(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta", "gamma"}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(132, 30)

	layout := harnessLayout(h)
	if layout.gutter != 1 || layout.sidebarWidth <= 0 || layout.activityWidth <= 0 {
		t.Fatalf("test setup: want a sidebar, an activity column and a gutter, got %+v", layout)
	}
	top := layout.tabBarHeight + layout.statusHeight
	cells := []rune(strings.Split(h.view(), "\n")[top])
	left, right := layout.chatLeft(), layout.chatLeft()+layout.chatWidth
	for _, cell := range []struct {
		x      int
		glyph  rune
		inChat bool
	}{
		{x: left - 1, glyph: ' ', inChat: false},
		{x: left, glyph: '╭', inChat: true},
		{x: right - 1, glyph: '╮', inChat: true},
		{x: right, glyph: ' ', inChat: false},
		{x: right + 1, glyph: '╭', inChat: false},
	} {
		if got := cells[cell.x]; got != cell.glyph {
			t.Errorf("cell %d of the pane title row = %q, want %q", cell.x, got, cell.glyph)
		}
		if got := mouseInChatRegion(tea.Mouse{X: cell.x, Y: top}, layout); got != cell.inChat {
			t.Errorf("mouseInChatRegion(x=%d) = %v, want %v", cell.x, got, cell.inChat)
		}
	}
}
