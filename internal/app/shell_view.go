package app

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func (m shellModel) View() tea.View {
	view := tea.NewView(m.viewContent())
	view.AltScreen = true
	view.ReportFocus = true
	if m.terminalOutput != nil {
		view.BackgroundColor = lipgloss.Color(m.canvasBackground())
	}
	if m.mouseEnabled {
		view.MouseMode = tea.MouseModeCellMotion
	}
	return view
}

func (m shellModel) viewContent() string {
	if m.splashActive() {
		return m.splashView()
	}
	layout := m.layout()
	// A full-screen overlay such as the theme picker is a page, not a docked
	// strip: it replaces the dashboard the same way the splash does.
	panel, overlayOpen := overlayPanelFor(m.overlays.active)
	if overlayOpen && panel.fullScreen {
		return panel.view(m, layout)
	}

	regions := make([]string, 0, 4)
	if layout.tabBarHeight > 0 {
		regions = append(regions, m.tabBarLine(layout.width))
	}
	if layout.statusHeight > 0 {
		regions = append(regions, m.statusLine(layout.width))
	}
	if layout.chat.height > 0 {
		chat := m.chatView(layout)
		if layout.sidebarWidth > 0 {
			chat = lipgloss.JoinHorizontal(lipgloss.Top, m.sidebarView(layout), chat)
		}
		if layout.activityWidth > 0 {
			chat = lipgloss.JoinHorizontal(lipgloss.Top, chat, m.activityLogView(layout))
		}
		regions = append(regions, chat)
	}
	switch layout.bodyTab {
	case tabStreamInfo:
		regions = append(regions, m.streamInfoView(layout))
	case tabMarkers:
		regions = append(regions, m.streamMarkersView(layout))
	}
	if layout.overlayKind != overlayNone {
		regions = append(regions, panel.view(m, layout))
	}
	if layout.composerHeight > 0 {
		regions = append(regions, m.composerView(layout))
	}
	if layout.helpHeight > 0 {
		regions = append(regions, m.helpView(layout.width, layout.helpHeight))
	}

	joined := lipgloss.JoinVertical(lipgloss.Left, regions...)
	rendered := lipgloss.NewStyle().
		Width(layout.width).
		Height(clampMin(m.height, 1)).
		Background(lipgloss.Color(m.canvasBackground())).
		Foreground(lipgloss.Color(m.theme.Foreground)).
		Render(joined)
	return rendered
}
