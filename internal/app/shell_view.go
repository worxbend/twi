package app

import (
	"strings"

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
	return paintCanvas(joined, layout.width, clampMin(m.height, 1), canvasPaint{fg: env.palette.Foreground, bg: env.tokens.Canvas}, m.channels)
}

// canvasPaint is the frame foreground and background applied to every cell.
type canvasPaint struct {
	fg string
	bg string
}

// paintCanvas applies the frame foreground and background. An already-sized
// frame only needs that SGR around each line. Lipgloss Width/Height walks
// every cell to do the same wrap, which dominates a steady View.
func paintCanvas(content string, width, height int, paint canvasPaint, channels *channelStateSet) string {
	if painted, ok := paintSizedCanvas(content, width, height, paint, channels); ok {
		return painted
	}
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Background(lipgloss.Color(paint.bg)).
		Foreground(lipgloss.Color(paint.fg)).
		Render(content)
}

func paintSizedCanvas(content string, width, height int, paint canvasPaint, channels *channelStateSet) (string, bool) {
	if height <= 0 || width <= 0 {
		return "", false
	}
	prefix, suffix, ok := canvasSGR(channels, paint.fg, paint.bg)
	if !ok {
		return "", false
	}
	lines := strings.Split(content, "\n")
	if len(lines) != height {
		return "", false
	}
	// A line shorter than the frame is padded by lipgloss. Display width is
	// at least the byte length, so this catches every short line.
	for _, line := range lines {
		if len(line) < width {
			return "", false
		}
	}
	var b strings.Builder
	extra := len(prefix) + len(suffix)
	b.Grow(len(content) + len(lines)*extra + len(lines))
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteString(suffix)
	}
	return b.String(), true
}

func canvasSGR(channels *channelStateSet, fg, bg string) (string, string, bool) {
	if channels == nil || fg == "" || bg == "" {
		return "", "", false
	}
	if ink := channels.ink; ink != nil && ink.fg == fg && ink.bg == bg {
		return ink.prefix, ink.suffix, true
	}
	sentinel := lipgloss.NewStyle().Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render("\x00")
	cut := strings.IndexByte(sentinel, 0)
	if cut < 0 {
		return "", "", false
	}
	channels.ink = &canvasInk{fg: fg, bg: bg, prefix: sentinel[:cut], suffix: sentinel[cut+1:]}
	return channels.ink.prefix, channels.ink.suffix, true
}
