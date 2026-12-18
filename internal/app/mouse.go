package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// onMouse is the entry point for every mouse event the terminal reports.
// It scrolls chat on a wheel event and otherwise routes a left-button press
// through the regions of the screen in the order they are stacked, from the
// overlay on top down to the chat pane behind it.
func onMouse(m *shellModel, msg tea.MouseMsg) tea.Cmd {
	// A full-screen overlay such as the theme page owns the whole screen, so
	// a click has nothing to hit outside it, even with the mouse enabled. A
	// strip overlay leaves the tab bar and sidebar on screen and clickable.
	if panel, open := overlayPanelFor(m.overlays.active); (open && panel.fullScreen) || !m.mouseEnabled {
		return nil
	}

	layout := m.layout()
	event := msg.Mouse()
	if _, wheel := msg.(tea.MouseWheelMsg); wheel && mouseInChatRegion(*m, event, layout) && !anyOverlayOpen(*m) {
		if rows := mouseWheelScrollRows(event); rows != 0 {
			scrollBy(m, rows)
			return nil
		}
	}

	if _, click := msg.(tea.MouseClickMsg); !click || event.Button != tea.MouseLeft {
		return nil
	}

	// An open overlay covers the composer and part of chat, so it gets first
	// refusal on every click; anything landing outside it dismisses nothing
	// and falls through to the regions still visible above.
	if overlayCmd, handled := handleOverlayMouse(m, event, layout); handled {
		return overlayCmd
	}
	if tab, ok := tabAtMouse(*m, event, layout); ok {
		return switchToTab(m, tab)
	}
	if index, closeHit, ok := sidebarRowAtMouse(*m, event, layout); ok {
		state := m.channels.states[m.channels.order[index]]
		if state == nil {
			return nil
		}
		if closeHit {
			return closeChannel(m, state.name)
		}
		m.focus = focusSidebar
		m.panes.sidebarSelected = index
		switchChannel(m, state.name)
		return nil
	}
	if mouseInComposer(*m, event, layout) {
		m.focus = focusComposer
		return nil
	}
	if message, ok := messageAtMouse(*m, event, layout); ok {
		m.focus = focusChat
		activeChannelState(*m).composer.replyTo = replyContextFromMessage(message)
		return nil
	}
	if mouseInChatRegion(*m, event, layout) {
		m.focus = focusChat
	}
	return nil
}

// mouseWheelScrollRows is how far one notch of the wheel scrolls chat:
// positive away from the newest message (wheel up), negative back towards it
// (wheel down), and zero for any other button.
func mouseWheelScrollRows(event tea.Mouse) int {
	switch event.Button {
	case tea.MouseWheelUp:
		return 3
	case tea.MouseWheelDown:
		return -3
	}
	return 0
}

// mouseInChatRegion reports whether the cursor is inside the chat pane,
// borders included.
func mouseInChatRegion(m shellModel, event tea.Mouse, layout shellLayout) bool {
	chatTop := layout.tabBarHeight + layout.statusHeight
	chatLeft := layout.sidebarWidth
	chatRight := layout.sidebarWidth + layout.chatWidth
	return event.X >= chatLeft &&
		event.X < chatRight &&
		event.Y >= chatTop &&
		event.Y < chatTop+layout.chat.height
}

// mouseInComposer reports whether the cursor is inside the composer strip at
// the bottom of the window. The composer spans the full width, so only the
// row really decides.
func mouseInComposer(m shellModel, event tea.Mouse, layout shellLayout) bool {
	composerTop := layout.tabBarHeight + layout.statusHeight + layout.chat.height + layout.overlay.height
	return event.X >= 0 &&
		event.X < layout.width &&
		event.Y >= composerTop &&
		event.Y < composerTop+layout.composerHeight
}

// messageAtMouse resolves the chat message drawn under the cursor, if any.
// Clicks on the pane border, on a group separator, or below the last message
// resolve to nothing.
func messageAtMouse(m shellModel, event tea.Mouse, layout shellLayout) (twitch.ChatMessage, bool) {
	if !mouseInChatRegion(m, event, layout) || layout.chat.contentHeight <= 0 {
		return twitch.ChatMessage{}, false
	}
	chatTop := layout.tabBarHeight + layout.statusHeight
	contentTop := chatTop
	if layout.chat.framed {
		contentTop++
	}
	contentRow := event.Y - contentTop
	if contentRow < 0 || contentRow >= layout.chat.contentHeight {
		return twitch.ChatMessage{}, false
	}
	return messageAtVisibleChatRow(m, layout, contentRow)
}

// messageAtVisibleChatRow maps a row of chat content - counted from the top
// of the visible area, not from the top of the history - back to the message
// that produced it. It indexes the same viewport window visibleChatRows
// draws, so the hit boxes cannot drift from what is on screen, and a click
// costs the window rather than a walk of the whole backlog. A row outside
// the visible area resolves to nothing.
func messageAtVisibleChatRow(m shellModel, layout shellLayout, contentRow int) (twitch.ChatMessage, bool) {
	if contentRow < 0 || contentRow >= layout.chat.contentHeight {
		return twitch.ChatMessage{}, false
	}
	if chatContentTooNarrow(m, layout) || m.channels.empty() {
		return twitch.ChatMessage{}, false
	}
	active := activeChannelState(m)
	viewport := active.ensureViewport()
	viewport.ensure(m, active, layout)
	// rel is where the window's first row sits inside blocks: the first
	// block can start above the visible area.
	blocks, rel, _ := viewport.visibleWindow(layout.chat.contentHeight, active.timeline.scrollOffset)
	target := rel + contentRow

	cursor := 0
	for _, block := range blocks {
		if block.separatorBefore {
			if target == cursor {
				return twitch.ChatMessage{}, false
			}
			cursor++
		}
		next := cursor + chatRowBlockRowCount(block)
		if target >= cursor && target < next {
			return selectableMessage(blockMessage(block))
		}
		cursor = next
	}
	return twitch.ChatMessage{}, false
}

// selectableMessage filters out messages that cannot be acted on. A message
// with no ID (a locally generated notice, for example) can be neither replied
// to nor inspected, so a click on it selects nothing.
func selectableMessage(message twitch.ChatMessage) (twitch.ChatMessage, bool) {
	if strings.TrimSpace(message.ID) == "" {
		return twitch.ChatMessage{}, false
	}
	return message, true
}

// tabAtMouse resolves which tab-bar entry sits under the cursor by rebuilding
// the same label run tabBarTabsForWidth renders, so the hit boxes cannot
// drift from what is drawn.
func tabAtMouse(m shellModel, event tea.Mouse, layout shellLayout) (shellTab, bool) {
	if layout.tabBarHeight <= 0 || event.Y != 0 {
		return 0, false
	}
	// Measure the same label run tabBarLine drew at this width, so the hit
	// boxes cannot drift from what is on screen.
	username, channel := tabBarContextParts(m)
	context := strings.Join(nonEmptyStrings(username, channel), "  ")
	drawn := tabBarTabsForWidth(m, context, layout.width)
	if drawn == activeTabLabel(m) {
		// Only the active tab fit; it is the whole clickable run.
		if event.X >= 0 && event.X < termtext.Width(drawn) {
			return m.activeTab, true
		}
		return 0, false
	}
	compact := !strings.Contains(drawn, ":")
	// tabBarTabsForWidth starts with one leading space and joins labels with two.
	cursor := 1
	for i, entry := range shellTabs {
		marker := " "
		if compact {
			marker = ""
		}
		if entry.tab == m.activeTab {
			marker = "*"
		}
		label := fmt.Sprintf("%s%d", marker, i+1)
		if !compact {
			label += ":" + entry.label
		}
		width := termtext.Width(label)
		if event.X >= cursor && event.X < cursor+width {
			return entry.tab, true
		}
		cursor += width + 2
	}
	return 0, false
}

// sidebarRowAtMouse resolves the channel under the cursor and reports
// whether the click landed on that row's close affordance rather than its
// name. The row is an offset into the window sidebarView draws. The
// affordance is only drawn on the focused, highlighted row, so a click can
// only close what the user can see is closable.
func sidebarRowAtMouse(m shellModel, event tea.Mouse, layout shellLayout) (index int, closeHit bool, ok bool) {
	if layout.sidebarWidth <= 0 || event.X < 0 || event.X >= layout.sidebarWidth {
		return 0, false, false
	}
	chatTop := layout.tabBarHeight + layout.statusHeight
	if event.Y < chatTop+1 || event.Y >= chatTop+layout.chat.height-1 {
		return 0, false, false
	}
	row := event.Y - chatTop - 1
	total := len(m.channels.order)
	index = sidebarWindowStart(total, layout.columnContentHeight(), m.panes.sidebarSelected) + row
	if index < 0 || index >= total {
		return 0, false, false
	}
	// The affordance occupies the last two content cells of the row, inside
	// the pane border.
	closeWidth := termtext.Width(sidebarCloseAffordance)
	closeStart := layout.sidebarWidth - 1 - closeWidth
	focused := m.focus == focusSidebar && !anyOverlayOpen(m)
	closeHit = focused &&
		index == m.panes.sidebarSelected &&
		layout.sidebarWidth-2 >= closeWidth &&
		event.X >= closeStart &&
		event.X < layout.sidebarWidth-1
	return index, closeHit, true
}

// overlayList is the entry list a click in a strip overlay selects from.
type overlayList struct {
	*widget.FilterList
	count int
	// headerRows is how many rows the overlay draws above its first entry:
	// the query header, plus a status row when one shows.
	headerRows int
}

// overlayRowAtMouse resolves which entry row of the bottom overlay (command
// palette, emote picker, or channel picker) sits under the cursor. All three
// render headerRows rows (a header and an optional status row) followed by
// their entries, so one hit test covers them.
func overlayRowAtMouse(event tea.Mouse, top int, pane paneGeometry, headerRows int) (int, bool) {
	if pane.height <= 0 || pane.contentHeight <= headerRows {
		return 0, false
	}
	contentTop := top
	if pane.framed {
		contentTop++
	}
	row := event.Y - contentTop - headerRows
	if row < 0 || row >= pane.contentHeight-headerRows {
		return 0, false
	}
	return row, true
}

// overlayTop returns the first screen row of the bottom overlay stack. Only
// one overlay is ever open at a time (openOverlay enforces it), so
// they all start directly below the chat pane.
func overlayTop(m shellModel, layout shellLayout) int {
	return layout.tabBarHeight + layout.statusHeight + layout.chat.height
}

// overlayClickIndex maps a click to the overlay list entry drawn under it,
// replaying the window the pane renders. inside reports whether the click
// landed on the pane's entry rows; valid reports whether an entry is drawn
// there.
func overlayClickIndex(event tea.Mouse, top int, pane paneGeometry, list overlayList) (index int, inside, valid bool) {
	row, inside := overlayRowAtMouse(event, top, pane, list.headerRows)
	if !inside {
		return 0, false, false
	}
	index = widget.ListWindowStart(list.Selected, list.count, pane.contentHeight-list.headerRows) + row
	return index, true, index >= 0 && index < list.count
}

// handleOverlayMouse routes a click inside an open bottom overlay to that
// overlay's selection, then runs it - matching the keyboard flow where
// moving the selection and pressing enter are one gesture with a mouse.
func handleOverlayMouse(m *shellModel, event tea.Mouse, layout shellLayout) (tea.Cmd, bool) {
	panel, open := overlayPanelFor(layout.overlayKind)
	if !open || panel.rows == nil {
		return nil, false
	}
	list := panel.rows(m)
	index, inside, valid := overlayClickIndex(event, overlayTop(*m, layout), layout.overlay, list)
	if !valid {
		return nil, inside
	}
	list.Selected = index
	return panel.choose(m), true
}
