package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/worxbend/twi/internal/config"
)

func TestClickTabBarSwitchesTabs(t *testing.T) {
	model := keymapModel(t)
	if model.activeTab != tabChat {
		t.Fatalf("initial tab = %v, want chat", model.activeTab)
	}

	// "2:Stream Info" starts after " *1:Chat" plus the two-space join.
	model = leftClick(model, 12, 0)
	if model.activeTab != tabStreamInfo {
		t.Fatalf("tab after clicking Stream Info = %v, want stream info", model.activeTab)
	}

	model = leftClick(model, 2, 0)
	if model.activeTab != tabChat {
		t.Fatalf("tab after clicking Chat = %v, want chat", model.activeTab)
	}
}

func TestClickSidebarCloseAffordanceClosesChannel(t *testing.T) {
	model := keymapModel(t)
	layout := model.layout()
	if layout.sidebarWidth <= 0 {
		t.Fatal("test setup: sidebar not visible")
	}
	model.focus = focusSidebar
	model.syncSidebarSelectionToActive()

	row := layout.tabBarHeight + layout.statusHeight + 1
	// Clicking the name switches; only the trailing glyph closes.
	model = leftClick(model, 3, row)
	if got := len(model.channels.channelNames()); got != 2 {
		t.Fatalf("channels after clicking a name = %d, want 2", got)
	}

	model = leftClick(model, layout.sidebarWidth-2, row)
	if got := model.channels.channelNames(); len(got) != 1 || got[0] != "beta" {
		t.Fatalf("channels after clicking the close glyph = %#v, want [beta]", got)
	}
}

func TestClickOverlayRowRunsThatEntry(t *testing.T) {
	model := keymapModel(t)
	model.overlays.active = overlayChannels
	layout := model.layout()
	if layout.overlay.height <= 0 {
		t.Fatal("test setup: channel picker not laid out")
	}

	entries := model.channelPickerEntries()
	if len(entries) < 2 {
		t.Fatalf("test setup: %d picker entries, want at least 2", len(entries))
	}
	// Row 0 of the overlay content is the header, so the second entry sits
	// two rows below the pane's top border.
	top := layout.tabBarHeight + layout.statusHeight + layout.chat.height
	model = leftClick(model, 4, top+3)
	if model.overlays.active == overlayChannels {
		t.Fatal("channelPicker.open after clicking an entry = true, want false")
	}
	if got, want := model.activeChannelName(), entries[1].login; got != want {
		t.Fatalf("active channel after clicking entry 1 = %q, want %q", got, want)
	}
}

// TestClickOverlayRowUnderAStatusRowRunsThatEntry covers FEAT-005's status
// row: while the follow list loads, the entries start one row lower, and a
// click must still land on the entry drawn under it.
func TestClickOverlayRowUnderAStatusRowRunsThatEntry(t *testing.T) {
	model := keymapModel(t)
	model.overlays.active = overlayChannels
	model.overlays.channelPicker.loading = true
	layout := model.layout()
	entries := model.channelPickerEntries()
	if len(entries) < 2 {
		t.Fatalf("test setup: %d picker entries, want at least 2", len(entries))
	}
	// Border, header and status row, then the entries.
	top := layout.tabBarHeight + layout.statusHeight + layout.chat.height
	model = leftClick(model, 4, top+4)
	if got, want := model.activeChannelName(), entries[1].login; got != want {
		t.Fatalf("active channel after clicking entry 1 = %q, want %q", got, want)
	}
}

func TestWheelStillScrollsChatWithNoOverlayOpen(t *testing.T) {
	model := keymapModel(t)
	model.activeChannelState().timeline.seedSettled(numberedMockMessages("alpha", 40))
	layout := model.layout()

	updated, _ := model.Update(tea.MouseWheelMsg(tea.Mouse{
		X:      layout.sidebarWidth + 2,
		Y:      layout.tabBarHeight + layout.statusHeight + 1,
		Button: tea.MouseWheelUp,
	}))
	model = updated.(shellModel)
	if model.activeChannelState().timeline.scrollOffset == 0 {
		t.Fatal("scrollOffset after a wheel-up over chat = 0, want scrolled")
	}
}

func TestMockShellMouseEventsWhenEnabled(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newMockModel("alpha", cfg)
	model.channels.ensure("alpha").timeline.seedSettled(numberedMockMessages("alpha", 12))
	model.channels.ensure("beta").timeline.seedSettled(numberedMockMessages("beta", 3))

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 88, Height: 16})
	model = updated.(shellModel)
	layout := model.layout()
	chatX := layout.sidebarWidth + 2
	contentY := layout.tabBarHeight + layout.statusHeight + 1

	updated, cmd := model.Update(tea.MouseWheelMsg{
		X:      chatX,
		Y:      contentY,
		Button: tea.MouseWheelUp,
	})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("mouse wheel returned command %#v, want nil", cmd)
	}
	if model.activeChannelState().timeline.scrollOffset == 0 {
		t.Fatal("mouse wheel up left scrollOffset at 0")
	}
	if !strings.Contains(model.View().Content, "message-08") {
		t.Fatalf("mouse-scrolled viewport missing older row:\n%s", model.View().Content)
	}

	sidebarContentY := layout.tabBarHeight + layout.statusHeight + 1
	betaY := sidebarContentY + 1
	updated, cmd = model.Update(tea.MouseClickMsg{
		X:      2,
		Y:      betaY,
		Button: tea.MouseLeft,
	})
	model = updated.(shellModel)
	if cmd != nil {
		if msg := cmd(); msg != nil {
			t.Fatalf("channel click command produced %T, want nil or no-op", msg)
		}
	}
	if got, want := model.activeChannelName(), "beta"; got != want {
		t.Fatalf("active channel after sidebar click = %q, want %q", got, want)
	}
	// Clicking a channel also focuses the channel list, so the close
	// affordance appears and j/k keep working on the list.
	if got, want := model.focus, focusSidebar; got != want {
		t.Fatalf("focus after sidebar click = %v, want %v", got, want)
	}
	if got, want := model.panes.sidebarSelected, 1; got != want {
		t.Fatalf("sidebar selection after click = %d, want %d", got, want)
	}

	composerY := layout.tabBarHeight + layout.statusHeight + layout.chat.height + 1
	updated, _ = model.Update(tea.MouseClickMsg{
		X:      10,
		Y:      composerY,
		Button: tea.MouseLeft,
	})
	model = updated.(shellModel)
	if got, want := model.focus, focusComposer; got != want {
		t.Fatalf("focus after composer click = %v, want %v", got, want)
	}

	if !model.channels.setActive("alpha") {
		t.Fatal("test setup failed to switch back to alpha")
	}
	model.activeChannelState().timeline.scrollOffset = 0
	layout = model.layout()
	latestY := layout.tabBarHeight + layout.statusHeight + 1 + layout.chat.contentHeight - 1
	updated, _ = model.Update(tea.MouseClickMsg{
		X:      layout.sidebarWidth + 4,
		Y:      latestY,
		Button: tea.MouseLeft,
	})
	model = updated.(shellModel)
	if model.activeChannelState().composer.replyTo == nil || model.activeChannelState().composer.replyTo.MessageID != "mock-11" {
		t.Fatalf("replyTo after message click = %#v, want mock-11", model.activeChannelState().composer.replyTo)
	}
	if got, want := model.focus, focusChat; got != want {
		t.Fatalf("focus after message click = %v, want %v", got, want)
	}
}

func TestMockShellMouseEventsIgnoredWhenDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.UI.EnableMouse = false
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newMockModel("alpha", cfg)
	model.channels.ensure("alpha").timeline.seedSettled(numberedMockMessages("alpha", 12))

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 88, Height: 12})
	model = updated.(shellModel)
	layout := model.layout()

	events := []tea.MouseWheelMsg{
		{X: layout.sidebarWidth + 2, Y: layout.tabBarHeight + layout.statusHeight + 1, Button: tea.MouseWheelUp},
		{X: 2, Y: layout.tabBarHeight + layout.statusHeight + 3, Button: tea.MouseLeft},
		{X: 10, Y: layout.tabBarHeight + layout.statusHeight + layout.chat.height + 1, Button: tea.MouseLeft},
		{X: layout.sidebarWidth + 4, Y: layout.tabBarHeight + layout.statusHeight + 1, Button: tea.MouseLeft},
	}
	for _, event := range events {
		updated, cmd := model.Update(event)
		if cmd != nil {
			t.Fatalf("disabled mouse event returned command %#v, want nil", cmd)
		}
		model = updated.(shellModel)
	}

	if got, want := model.activeChannelName(), "alpha"; got != want {
		t.Fatalf("active channel after disabled mouse events = %q, want %q", got, want)
	}
	if got := model.activeChannelState().timeline.scrollOffset; got != 0 {
		t.Fatalf("scrollOffset after disabled mouse events = %d, want 0", got)
	}
	if got, want := model.focus, focusChat; got != want {
		t.Fatalf("focus after disabled mouse events = %v, want %v", got, want)
	}
	if model.activeChannelState().composer.replyTo != nil {
		t.Fatalf("replyTo after disabled mouse events = %#v, want nil", model.activeChannelState().composer.replyTo)
	}
}

func TestClickTabBarWithCompactFallback(t *testing.T) {
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.EnableMouse = true
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newMockModel("alpha", cfg)
	updated, _ := model.Update(tea.WindowSizeMsg{Width: 20, Height: 16})
	model = updated.(shellModel)

	// At 20 columns the tab bar falls back to compact "*1 2 3" labels, where
	// tab 2's cell sits at X=5. The hit test must measure the drawn compact
	// run, not the full "1:Chat ..." labels the bar had no room for.
	model = leftClick(model, 5, 0)
	if model.activeTab != tabStreamInfo {
		t.Fatalf("tab after clicking compact tab 2 = %v, want stream info", model.activeTab)
	}

	model = leftClick(model, 8, 0)
	if model.activeTab != tabMarkers {
		t.Fatalf("tab after clicking compact tab 3 = %v, want misc", model.activeTab)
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
		list := overlayList{filterList: &filterList{selected: test.selected}, count: test.count, headerRows: 1}
		if test.status {
			list.headerRows = 2
		}
		index, inside, valid := overlayClickIndex(tea.Mouse{Y: test.y}, 10, test.pane, list)
		if inside != test.inside || valid != test.valid || (valid && index != test.index) {
			t.Errorf("%s: got (%d, %v, %v), want (%d, %v, %v)", test.name, index, inside, valid, test.index, test.inside, test.valid)
		}
	}
}
