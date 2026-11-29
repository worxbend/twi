package app

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func (m shellModel) View() tea.View {
	view := tea.NewView(viewContent(m))
	view.AltScreen = true
	view.ReportFocus = true
	if m.terminalOutput != nil {
		view.BackgroundColor = lipgloss.Color(canvasBackground(m))
	}
	if m.mouseEnabled {
		view.MouseMode = tea.MouseModeCellMotion
	}
	return view
}

func viewContent(m shellModel) string {
	if splashActive(m) {
		return splashView(m)
	}
	env := makeViewEnv(m, m.layout())
	layout := env.layout
	// A full-screen overlay such as the theme picker is a page, not a docked
	// strip: it replaces the dashboard the same way the splash does.
	panel, overlayOpen := overlayPanelFor(m.overlays.active)
	if env.overlayOpen && overlayOpen && panel.fullScreen {
		return panel.view(m, layout)
	}

	regions := make([]string, 0, 4)
	if layout.tabBarHeight > 0 {
		regions = append(regions, tabBarLine(m, layout.width))
	}
	if layout.statusHeight > 0 {
		regions = append(regions, statusLine(m, layout.width))
	}
	if layout.chat.height > 0 {
		chat := chatView(m, layout)
		if layout.sidebarWidth > 0 {
			chat = lipgloss.JoinHorizontal(lipgloss.Top, sidebarView(m, layout), chat)
		}
		if layout.activityWidth > 0 {
			chat = lipgloss.JoinHorizontal(lipgloss.Top, chat, activityLogView(m, layout))
		}
		regions = append(regions, chat)
	}
	switch layout.bodyTab {
	case tabStreamInfo:
		regions = append(regions, streamInfoView(m, layout))
	case tabMarkers:
		regions = append(regions, streamMarkersView(m, layout))
	}
	if layout.overlayKind != overlayNone {
		regions = append(regions, panel.view(m, layout))
	}
	if layout.composerHeight > 0 {
		regions = append(regions, composerView(m, layout))
	}
	if layout.helpHeight > 0 {
		regions = append(regions, helpView(m, layout.width, layout.helpHeight))
	}

	joined := lipgloss.JoinVertical(lipgloss.Left, regions...)
	rendered := lipgloss.NewStyle().
		Width(layout.width).
		Height(clampMin(m.height, 1)).
		Background(lipgloss.Color(env.tokens.Canvas)).
		Foreground(lipgloss.Color(env.palette.Foreground)).
		Render(joined)
	return rendered
}
