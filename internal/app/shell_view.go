package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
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
	rows := dashboardRows(m, layout, panel)
	return chrome.PaintCanvas(rows, layout.width, max(m.height, 1), m.theme.canvas)
}

// dashboardRows stacks the regions layout sized, top to bottom, with the
// sidebar and the activity column zipped beside the chat. Each region is
// already the frame's width, so the rows need only line breaks between them.
func dashboardRows(m shellModel, layout shellLayout, panel overlayPanel) string {
	regions := make([]string, 0, 4)
	if layout.tabBarHeight > 0 {
		regions = append(regions, tabBarLine(m, layout.width))
	}
	if layout.statusHeight > 0 {
		regions = append(regions, statusLine(m, layout.width))
	}
	if layout.chat.height > 0 {
		chat, gutter := chatView(m, layout), paneGutter(m, layout)
		if layout.sidebarWidth > 0 {
			chat = widget.JoinColumnsWith(sidebarView(m, layout), gutter, chat)
		}
		if layout.activityWidth > 0 {
			chat = widget.JoinColumnsWith(chat, gutter, activityLogView(m, layout))
		}
		regions = append(regions, chat)
	}
	if spec, ok := tabSpecFor(layout.bodyTab); ok && spec.fullBody && spec.view != nil {
		regions = append(regions, spec.view(m, layout))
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
	return strings.Join(regions, "\n")
}

// paneGutter is the blank canvas cell layout sets between side-by-side
// panes, or "" when it sets none.
func paneGutter(m shellModel, layout shellLayout) string {
	if layout.gutter == 0 {
		return ""
	}
	if gutter := m.theme.canvas.GutterCell(); gutter != "" {
		return gutter
	}
	return widget.BackgroundSpaces(layout.gutter, tokens(m).Canvas)
}
