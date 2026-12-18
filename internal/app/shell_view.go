package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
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
	return paintCanvas(rows, layout.width, max(m.height, 1), m.theme.canvas)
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
	if ink := m.theme.canvas; ink.ok {
		return ink.gutter
	}
	return widget.BackgroundSpaces(layout.gutter, tokens(m).Canvas)
}

// canvasInk is the frame foreground and background applied to every cell,
// and the SGR lipgloss wraps one line in them with: prefix and suffix, and
// gutter, one blank cell in it. ok is false when lipgloss draws none.
type canvasInk struct {
	fg, bg                 string
	prefix, suffix, gutter string
	ok                     bool
}

// newCanvasInk formats the SGR once per palette (activeTheme.canvas), so
// no frame asks lipgloss for it again.
func newCanvasInk(fg, bg string) canvasInk {
	ink := canvasInk{fg: fg, bg: bg}
	if fg == "" || bg == "" {
		return ink
	}
	sentinel := lipgloss.NewStyle().Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render("\x00")
	if prefix, suffix, ok := strings.Cut(sentinel, "\x00"); ok {
		ink.prefix, ink.suffix, ink.gutter, ink.ok = prefix, suffix, prefix+" "+suffix, true
	}
	return ink
}

// paintCanvas applies the frame foreground and background. An already-sized
// frame only needs that SGR around each line, far cheaper than Lip Gloss
// walking every cell; any other frame is clipped first, never wrapped.
func paintCanvas(content string, width, height int, ink canvasInk) string {
	if painted, ok := paintSizedCanvas(content, width, height, ink); ok {
		return painted
	}
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Background(lipgloss.Color(ink.bg)).
		Foreground(lipgloss.Color(ink.fg)).
		Render(widget.ClipBlock(content, width, height))
}

func paintSizedCanvas(content string, width, height int, ink canvasInk) (string, bool) {
	if height <= 0 || width <= 0 || !ink.ok {
		return "", false
	}
	prefix, suffix := ink.prefix, ink.suffix
	// The fallback pads lines narrower than width and clips wider ones.
	lines := 0
	for line := range strings.SplitSeq(content, "\n") {
		lines++
		if lines > height || ansi.StringWidth(line) != width {
			return "", false
		}
	}
	if lines != height {
		return "", false
	}
	var b strings.Builder
	extra := len(prefix) + len(suffix)
	b.Grow(len(content) + height*extra + height)
	for line := range strings.SplitSeq(content, "\n") {
		// Every line is width > 0 cells, so only the first finds b empty.
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(prefix)
		b.WriteString(line)
		b.WriteString(suffix)
	}
	return b.String(), true
}
