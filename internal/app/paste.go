package app

import tea "charm.land/bubbletea/v2"

// handlePaste routes clipboard text directly to the active input. Pasted
// shortcut names and single letters must never invoke commands or send chat.
// Every input inserts through lineEditor, which sanitizes the text.
func (m shellModel) handlePaste(content string) (shellModel, tea.Cmd) {
	panel, overlayOpen := overlayPanelFor(m.overlays.active)
	switch {
	case m.splashActive():
		m.frames.splashSkipped = true
	case overlayOpen && panel.handlePaste != nil:
		return panel.handlePaste(m, content)
	case overlayOpen && panel.fullScreen:
		// A full-screen page hides every input behind it, so a paste it
		// does not take is dropped.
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
