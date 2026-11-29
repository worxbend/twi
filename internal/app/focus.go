package app

type shellFocus int

const (
	focusChat shellFocus = iota
	focusComposer
	focusSidebar
)

func (m *shellModel) cycleFocus() {
	switch m.focus {
	case focusChat:
		m.focus = focusComposer
	case focusComposer:
		// The sidebar only joins the cycle while it is on screen, so tab
		// never stops on something invisible.
		if m.layout().sidebarWidth > 0 {
			m.syncSidebarSelectionToActive()
			m.focus = focusSidebar
			return
		}
		m.focus = focusChat
	default:
		m.focus = focusChat
	}
}

func (m shellModel) focusName() string {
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
