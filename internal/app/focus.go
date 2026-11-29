package app

type shellFocus int

const (
	focusChat shellFocus = iota
	focusComposer
	focusSidebar
)

func cycleFocus(m *shellModel) {
	switch m.focus {
	case focusChat:
		m.focus = focusComposer
	case focusComposer:
		// The sidebar only joins the cycle while it is on screen, so tab
		// never stops on something invisible.
		if m.layout().sidebarWidth > 0 {
			syncSidebarSelectionToActive(m)
			m.focus = focusSidebar
			return
		}
		m.focus = focusChat
	default:
		m.focus = focusChat
	}
}

func focusName(m shellModel) string {
	if m.overlays.active == overlayPalette {
		return "palette"
	}
	if m.focus == focusComposer {
		return "composer"
	}
	if m.focus == focusSidebar {
		return "channels"
	}
	return "chat"
}
