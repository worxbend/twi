package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

const (
	// sidebarCloseAffordance marks the highlighted sidebar row as closable
	// with x (keyboard) or a click on the glyph itself (mouse).
	sidebarCloseAffordance = " ✕"
)

// activeChatterLabel renders the active chatter count in the chat pane title
// (JOIN/PART presence when available, else "~" + recent speakers).
func activeChatterLabel(m shellModel) string {
	state := activeChannelState(m)
	count := 0
	membershipSeen := false
	if state.roster != nil {
		count = state.roster.ActiveCount(chatMetaNow(m))
		membershipSeen = state.roster.MembershipSeen()
	}
	if membershipSeen {
		return fmt.Sprintf("👥 %d", count)
	}
	return fmt.Sprintf("👥 ~%d", count)
}

func sidebarView(m shellModel, layout shellLayout) string {
	if layout.sidebarWidth <= 0 {
		return ""
	}
	contentWidth := max(layout.sidebarWidth-2, 1)
	rows := layout.columnContentHeight()
	focused := m.focus == focusSidebar && !anyOverlayOpen(m)
	selected := m.panes.sidebarSelected
	lines := make([]string, 0, rows)
	total := len(m.channels.order)
	start := sidebarWindowStart(total, rows, selected)
	for index := start; index < min(start+rows, total); index++ {
		key := m.channels.order[index]
		state := m.channels.states[key]
		if state == nil {
			continue
		}
		// The close affordance is only drawn on the highlighted row while
		// the sidebar has focus, so it reads as "x closes this" rather than
		// as decoration on every channel.
		showClose := focused && index == selected
		lines = append(lines, sidebarChannelLine(m, state, key == m.channels.active, contentWidth, showClose))
	}
	if total == 0 {
		lines = append(lines, termtext.Fit(" (none open)", contentWidth))
	}
	for len(lines) < rows {
		lines = append(lines, termtext.Fit("", contentWidth))
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}

	return renderPane(m, paneSpec{
		icon:          m.paneIcon(paneChannels),
		title:         fmt.Sprintf("Channels · %02d", m.channels.channelCount()),
		content:       strings.Join(lines, "\n"),
		width:         layout.sidebarWidth,
		contentHeight: rows,
		accent:        m.frameAccent(),
		focused:       focused,
	})
}

// sidebarWindowStart is the first channel a sidebar of height rows draws so
// the highlighted channel stays on screen, centered the way the other lists
// are. sidebarRowAtMouse uses the same window, so a click lands on the
// channel the pane actually drew.
func sidebarWindowStart(total, height, selected int) int {
	return widget.ListWindowStart(selected, total, height)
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
// call, which only colors text up to its first embedded reset
// (render.TestOuterBackgroundStopsAtFirstInnerReset), so every segment after
// the glyph would otherwise fall through to the terminal's own default
// background.
func sidebarChannelLine(m shellModel, state *channelState, active bool, contentWidth int, showClose bool) string {
	marker := " "
	if active {
		marker = ">"
	}
	status := channelStatusIndicator(state.status.Status)
	statusColor := channelStatusColor(state.status.Status, m.theme.Palette)
	suffix := ""
	if state.timeline.unread > 0 {
		suffix += fmt.Sprintf(" %d", state.timeline.unread)
	}
	if state.messageFilters.Active() {
		suffix += " f"
	}

	closeWidth := termtext.Width(sidebarCloseAffordance)
	drawClose := showClose && contentWidth >= closeWidth
	budget := contentWidth
	if drawClose {
		budget = contentWidth - closeWidth
	}

	var b strings.Builder
	used := 0
	write := func(value, foreground string, bold bool) {
		value = termtext.Fit(value, min(termtext.Width(value), max(budget-used, 0)))
		if value == "" {
			return
		}
		b.WriteString(widget.StyledText(value, foreground, m.theme.Surface, bold))
		used += termtext.Width(value)
	}

	write(marker, m.theme.Foreground, false)
	write(" "+status, statusColor, true)
	write(" #"+state.name, m.theme.Foreground, false)
	write(suffix, m.theme.Muted, false)

	if drawClose {
		b.WriteString(widget.BackgroundSpaces(budget-used, m.theme.Surface))
		b.WriteString(widget.StyledText(sidebarCloseAffordance, m.theme.Muted, m.theme.Surface, false))
	} else {
		b.WriteString(widget.BackgroundSpaces(contentWidth-used, m.theme.Surface))
	}
	return b.String()
}
