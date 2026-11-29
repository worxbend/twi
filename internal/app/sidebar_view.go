package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

const (
	// sidebarCloseAffordance marks the highlighted sidebar row as closable
	// with x (keyboard) or a click on the glyph itself (mouse).
	sidebarCloseAffordance = " ✕"
)

// activeChatterLabel renders the live count of chatters twi considers active
// in the current channel. It lives in the chat pane title so it is visible on
// every frame rather than being dropped by the status bar's width budget.
//
// The count is best-effort by construction (see chatterRoster): with
// membership it is JOIN/PART presence, without it, recent speakers. The "~"
// marks the second case so a small number does not read as an authoritative
// viewer count.
func (m shellModel) activeChatterLabel() string {
	state := m.activeChannelState()
	if state == nil {
		return "👥 0"
	}
	count := 0
	membershipSeen := false
	if state.roster != nil {
		count = state.roster.activeCount(m.metricsNow())
		membershipSeen = state.roster.membershipSeen
	}
	if membershipSeen {
		return fmt.Sprintf("👥 %d", count)
	}
	return fmt.Sprintf("👥 ~%d", count)
}

func (m shellModel) sidebarView(layout shellLayout) string {
	if layout.sidebarWidth <= 0 {
		return ""
	}
	contentWidth := clampMin(layout.sidebarWidth-2, 1)
	focused := m.focus == focusSidebar && !m.anyOverlayOpen()
	selected := m.panes.sidebarSelected
	lines := make([]string, 0, layout.sidebarContentHeight)
	for index, key := range m.channels.order {
		state := m.channels.states[key]
		if state == nil {
			continue
		}
		// The close affordance is only drawn on the highlighted row while
		// the sidebar has focus, so it reads as "x closes this" rather than
		// as decoration on every channel.
		showClose := focused && index == selected
		lines = append(lines, m.sidebarChannelLine(state, key == m.channels.active, contentWidth, showClose))
	}
	if len(m.channels.order) == 0 {
		lines = append(lines, termtext.Fit(" (none open)", contentWidth))
	}
	for len(lines) < layout.sidebarContentHeight {
		lines = append(lines, termtext.Fit("", contentWidth))
	}
	if len(lines) > layout.sidebarContentHeight {
		lines = lines[:layout.sidebarContentHeight]
	}

	return m.renderPane(paneSpec{
		icon:          "📡",
		title:         fmt.Sprintf("Channels · %02d", len(m.channels.channelNames())),
		content:       strings.Join(lines, "\n"),
		width:         layout.sidebarWidth,
		contentHeight: layout.sidebarContentHeight,
		accent:        m.theme.Success,
		focused:       focused,
	})
}

func channelStatusIndicator(status livechat.ConnectionStatus) string {
	switch status {
	case livechat.ConnectionConnected:
		return "*"
	case livechat.ConnectionConnecting, livechat.ConnectionReconnecting:
		return "~"
	case livechat.ConnectionFailed, livechat.ConnectionDisconnected, livechat.ConnectionClosed:
		return "!"
	default:
		return "-"
	}
}

// channelStatusColor pairs channelStatusIndicator's glyph with the color that
// makes a channel's connection state readable at a glance in the sidebar:
// green once connected, amber while that is still being negotiated, red once
// it has failed outright.
func channelStatusColor(status livechat.ConnectionStatus, palette theme.Palette) string {
	switch status {
	case livechat.ConnectionConnected:
		return palette.Success
	case livechat.ConnectionConnecting, livechat.ConnectionReconnecting:
		return palette.Warning
	case livechat.ConnectionFailed, livechat.ConnectionDisconnected, livechat.ConnectionClosed:
		return palette.Error
	default:
		return palette.Muted
	}
}

// sidebarChannelLine renders one channel row: a marker for the active
// channel, a status glyph colored by connection state, the channel name, and
// trailing unread/filter flags - then, on the highlighted row while the
// sidebar has focus, the close affordance. Segments are styled individually
// with an explicit Surface background (matching activityLogLine's own
// reasoning): renderPane wraps the joined content in one outer Background()
// call, which in lipgloss v1.1.0 only colors text up to its first embedded
// reset, so every segment after the glyph would otherwise fall through to
// the terminal's own default background.
func (m shellModel) sidebarChannelLine(state *channelState, active bool, contentWidth int, showClose bool) string {
	marker := " "
	if active {
		marker = ">"
	}
	status := channelStatusIndicator(state.status.Status)
	statusColor := channelStatusColor(state.status.Status, m.theme)
	suffix := ""
	if state.unread > 0 {
		suffix += fmt.Sprintf(" %d", state.unread)
	}
	if state.messageFilters.active() {
		suffix += " f"
	}

	budget := contentWidth
	if showClose {
		budget = clampMin(contentWidth-termtext.Width(sidebarCloseAffordance), 0)
	}

	var b strings.Builder
	used := 0
	write := func(value, foreground string, bold bool) {
		value = termtext.Fit(value, min(termtext.Width(value), clampMin(budget-used, 0)))
		if value == "" {
			return
		}
		b.WriteString(paneStyledText(value, foreground, m.theme.Surface, bold))
		used += termtext.Width(value)
	}

	write(marker, m.theme.Foreground, false)
	write(" "+status, statusColor, true)
	write(" #"+state.name, m.theme.Foreground, false)
	write(suffix, m.theme.Muted, false)

	if showClose {
		b.WriteString(paneStyledText(sidebarCloseAffordance, m.theme.Muted, m.theme.Surface, false))
	}
	return b.String()
}
