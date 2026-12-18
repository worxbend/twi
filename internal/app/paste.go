package app

import tea "charm.land/bubbletea/v2"

// handlePaste routes clipboard text directly to the active input. Pasted
// shortcut names and single letters must never invoke commands or send chat.
// Every input inserts through widget.LineEditor, which sanitizes the text.
func handlePaste(m *shellModel, content string) tea.Cmd {
	panel, overlayOpen := overlayPanelFor(m.overlays.active)
	switch {
	case splashActive(*m):
		m.frames.splashSkipped = true
	case overlayOpen && panel.handlePaste != nil:
		return panel.handlePaste(m, content)
	case overlayOpen && panel.fullScreen:
		// A full-screen page hides every input behind it, so a paste it
		// does not take is dropped.
	default:
		if spec, ok := tabSpecFor(m.activeTab); ok && spec.handlePaste != nil {
			return spec.handlePaste(m, content)
		}
	}
	return nil
}
