package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// handlePaste routes clipboard text directly to the active input. Pasted
// shortcut names and single letters must never invoke commands or send chat.
// Every input inserts through lineEditor, which sanitizes the text.
func (m shellModel) handlePaste(content string) (shellModel, tea.Cmd) {
	switch {
	case m.splashActive():
		m.frames.splashSkipped = true
	case m.overlays.active == overlayPalette:
		m.overlays.palette.insert([]rune(content))
		m.overlays.palette.clamp(len(m.visibleCommandPaletteCommands()))
		m.refreshPaletteReveal(time.Now())
	case m.overlays.active == overlayEmotes:
		m.overlays.emotePicker.insert([]rune(content))
		m.overlays.emotePicker.clamp(len(m.visibleEmotePickerEntries()))
	case m.overlays.active == overlayChannels:
		m.overlays.channelPicker.insert([]rune(content))
	case m.overlays.active == overlayCategory:
		m.overlays.categoryPicker.insert([]rune(content))
		return m, m.debounceCategorySearch()
	case m.overlays.active == overlayTheme:
	case m.activeTab == tabStreamInfo && m.streamInfo.editing:
		m.streamInfo.editor.insert(content)
	case m.activeTab == tabMarkers && m.markers.editing:
		m.markers.editor.insert(content)
	case m.activeTab == tabChat && m.focus == focusComposer:
		m.insertComposerText(content)
		m.resetMentionSelection()
	}
	return m, nil
}
