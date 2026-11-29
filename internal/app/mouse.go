package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/twitch"
)

// handleMouse is the entry point for every mouse event the terminal reports.
// It scrolls chat on a wheel event and otherwise routes a left-button press
// through the regions of the screen in the order they are stacked, from the
// overlay on top down to the chat pane behind it.
func (m *shellModel) handleMouse(msg tea.MouseMsg) (shellModel, tea.Cmd) {
	if !m.mouseEnabled {
		return *m, nil
	}

	layout := m.layout()
	event := msg.Mouse()
	if _, wheel := msg.(tea.MouseWheelMsg); wheel && m.mouseInChatRegion(event, layout) && !m.anyOverlayOpen() {
		switch {
		case isMouseWheelUp(event):
			m.scrollBy(3)
			return *m, nil
		case isMouseWheelDown(event):
			m.scrollBy(-3)
			return *m, nil
		}
	}

	if _, click := msg.(tea.MouseClickMsg); !click || event.Button != tea.MouseLeft {
		return *m, nil
	}

	// An open overlay covers the composer and part of chat, so it gets first
	// refusal on every click; anything landing outside it dismisses nothing
	// and falls through to the regions still visible above.
	if model, cmd, handled := m.handleOverlayMouse(event, layout); handled {
		return model, cmd
	}
	if tab, ok := m.tabAtMouse(event, layout); ok {
		return m.switchToTab(tab)
	}
	if index, closeHit, ok := m.sidebarRowAtMouse(event, layout); ok {
		state := m.channels.states[m.channels.order[index]]
		if state == nil {
			return *m, nil
		}
		if closeHit {
			return m.closeChannel(state.name)
		}
		m.focus = focusSidebar
		m.panes.sidebarSelected = index
		if m.channels.setActive(state.name) {
			m.clampScroll()
			return m.withAsyncAssetCommands(nil)
		}
		return *m, nil
	}
	if m.mouseInComposer(event, layout) {
		m.focus = focusComposer
		return *m, nil
	}
	if message, ok := m.messageAtMouse(event, layout); ok {
		m.focus = focusChat
		m.activeChannelState().composer.replyTo = replyContextFromMessage(message)
		return *m, nil
	}
	if m.mouseInChatRegion(event, layout) {
		m.focus = focusChat
	}
	return *m, nil
}

// isMouseWheelUp reports whether the event is one notch of the wheel away
// from the newest message.
func isMouseWheelUp(event tea.Mouse) bool {
	return event.Button == tea.MouseWheelUp
}

// isMouseWheelDown reports whether the event is one notch of the wheel back
// towards the newest message.
func isMouseWheelDown(event tea.Mouse) bool {
	return event.Button == tea.MouseWheelDown
}

// mouseInChatRegion reports whether the cursor is inside the chat pane,
// borders included.
func (m shellModel) mouseInChatRegion(event tea.Mouse, layout shellLayout) bool {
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
func (m shellModel) mouseInComposer(event tea.Mouse, layout shellLayout) bool {
	composerTop := layout.tabBarHeight + layout.statusHeight + layout.chat.height
	return event.X >= 0 &&
		event.X < layout.width &&
		event.Y >= composerTop &&
		event.Y < composerTop+layout.composerHeight
}

// messageAtMouse resolves the chat message drawn under the cursor, if any.
// Clicks on the pane border, on a group separator, or below the last message
// resolve to nothing.
func (m shellModel) messageAtMouse(event tea.Mouse, layout shellLayout) (twitch.ChatMessage, bool) {
	if !m.mouseInChatRegion(event, layout) || layout.chat.contentHeight <= 0 {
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
	return m.messageAtVisibleChatRow(layout, contentRow)
}

// messageAtVisibleChatRow maps a row of chat content - counted from the top
// of the visible area, not from the top of the history - back to the message
// that produced it. It replays the same windowing arithmetic the renderer
// uses, so the hit boxes cannot drift from what is drawn.
func (m shellModel) messageAtVisibleChatRow(layout shellLayout, contentRow int) (twitch.ChatMessage, bool) {
	active := m.activeChannelState()
	blocks := m.visibleChatRowBlocks(layout)
	totalRows := chatRowBlockCount(blocks)

	start := chatWindowStart(totalRows, layout.chat.contentHeight, active.timeline.scrollOffset)
	target := start + contentRow
	if target < 0 || target >= totalRows {
		return twitch.ChatMessage{}, false
	}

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
			return selectableMessage(block.message)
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
// the same label run tabBarTabs renders, so the hit boxes cannot drift from
// what is drawn.
func (m shellModel) tabAtMouse(event tea.Mouse, layout shellLayout) (shellTab, bool) {
	if layout.tabBarHeight <= 0 || event.Y != 0 {
		return 0, false
	}
	// Measure the same label run tabBarLine drew at this width, so the hit
	// boxes cannot drift from what is on screen.
	username, channel := m.tabBarContextParts()
	context := strings.Join(nonEmptyStrings(username, channel), "  ")
	drawn := m.tabBarTabsForWidth(context, layout.width)
	if drawn == m.activeTabLabel() {
		// Only the active tab fit; it is the whole clickable run.
		if event.X >= 0 && event.X < uniseg.StringWidth(drawn) {
			return m.activeTab, true
		}
		return 0, false
	}
	compact := !strings.Contains(drawn, ":")
	// tabBarTabs starts with one leading space and joins labels with two.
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
		width := uniseg.StringWidth(label)
		if event.X >= cursor && event.X < cursor+width {
			return entry.tab, true
		}
		cursor += width + 2
	}
	return 0, false
}

// sidebarRowAtMouse resolves the sidebar row under the cursor and reports
// whether the click landed on that row's close affordance rather than its
// name. The affordance is only drawn on the focused, highlighted row, so a
// click can only close what the user can see is closable.
func (m shellModel) sidebarRowAtMouse(event tea.Mouse, layout shellLayout) (index int, closeHit bool, ok bool) {
	if layout.sidebarWidth <= 0 || event.X < 0 || event.X >= layout.sidebarWidth {
		return 0, false, false
	}
	chatTop := layout.tabBarHeight + layout.statusHeight
	if event.Y < chatTop+1 || event.Y >= chatTop+layout.chat.height-1 {
		return 0, false, false
	}
	index = event.Y - chatTop - 1
	if index < 0 || index >= len(m.channels.order) {
		return 0, false, false
	}
	// The affordance occupies the last two content cells of the row, inside
	// the pane border.
	closeStart := layout.sidebarWidth - 1 - uniseg.StringWidth(sidebarCloseAffordance)
	focused := m.focus == focusSidebar && !m.anyOverlayOpen()
	closeHit = focused && index == m.panes.sidebarSelected && event.X >= closeStart
	return index, closeHit, true
}

// overlayRowAtMouse resolves which row of the bottom overlay (command
// palette, emote picker, or channel picker) sits under the cursor. All three
// render a one-line header followed by their entries, so one hit test covers
// them.
func overlayRowAtMouse(event tea.Mouse, top int, pane paneGeometry) (int, bool) {
	if pane.height <= 0 || pane.contentHeight <= 1 {
		return 0, false
	}
	contentTop := top
	if pane.framed {
		contentTop++
	}
	// Row 0 of the content is the header; entries start below it.
	row := event.Y - contentTop - 1
	if row < 0 || row >= pane.contentHeight-1 {
		return 0, false
	}
	return row, true
}

// overlayTop returns the first screen row of the bottom overlay stack. Only
// one overlay is ever open at a time (openOverlay enforces it), so
// they all start directly below the chat pane.
func (m shellModel) overlayTop(layout shellLayout) int {
	return layout.tabBarHeight + layout.statusHeight + layout.chat.height
}

// overlayClickIndex maps a click to the overlay list entry drawn under it,
// replaying the window the pane renders. inside reports whether the click
// landed on the pane's entry rows; valid reports whether an entry is drawn
// there.
func overlayClickIndex(event tea.Mouse, top int, pane paneGeometry, selected, count int) (index int, inside, valid bool) {
	row, inside := overlayRowAtMouse(event, top, pane)
	if !inside {
		return 0, false, false
	}
	index = paletteWindowStart(selected, count, pane.contentHeight-1) + row
	return index, true, index >= 0 && index < count
}

// clickHandled marks a click that ran an overlay selection as handled.
func clickHandled(model shellModel, cmd tea.Cmd) (shellModel, tea.Cmd, bool) {
	return model, cmd, true
}

// handleOverlayMouse routes a click inside an open bottom overlay to that
// overlay's selection, then runs it - matching the keyboard flow where
// moving the selection and pressing enter are one gesture with a mouse.
func (m shellModel) handleOverlayMouse(event tea.Mouse, layout shellLayout) (shellModel, tea.Cmd, bool) {
	top := m.overlayTop(layout)
	switch layout.overlayKind {
	case overlayPalette:
		index, inside, valid := overlayClickIndex(event, top, layout.overlay, m.overlays.palette.selected, len(m.visibleCommandPaletteCommands()))
		if !valid {
			return m, nil, inside
		}
		m.overlays.palette.selected = index
		return clickHandled(m.executeCommandPaletteSelection())
	case overlayEmotes:
		index, inside, valid := overlayClickIndex(event, top, layout.overlay, m.overlays.emotePicker.selected, len(m.visibleEmotePickerEntries()))
		if !valid {
			return m, nil, inside
		}
		m.overlays.emotePicker.selected = index
		return clickHandled(m.executeEmotePickerSelection())
	case overlayChannels:
		index, inside, valid := overlayClickIndex(event, top, layout.overlay, m.overlays.channelPicker.selected, len(m.channelPickerEntries()))
		if !valid {
			return m, nil, inside
		}
		m.overlays.channelPicker.selected = index
		return clickHandled(m.commitChannelPickerSelection())
	}
	return m, nil, false
}
