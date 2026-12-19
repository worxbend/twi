package app

import (
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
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
	label := chrome.Thousands(count) + " chatters"
	if count == 1 {
		label = "1 chatter"
	}
	if membershipSeen {
		return label
	}
	return "~" + label
}

func sidebarView(m shellModel, layout shellLayout) string {
	if layout.sidebarWidth <= 0 {
		return ""
	}
	contentWidth := max(layout.sidebarWidth-2, 1)
	rows := layout.columnContentHeight()
	focused := m.focus == focusSidebar && !anyOverlayOpen(m)
	selected := m.panes.sidebarSelected
	inks := &m.theme.sidebar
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
		lines = append(lines, inks.Line(chrome.SidebarRow{
			Name: state.name, Status: state.status.Status, Unread: state.timeline.unread,
			Filtered: state.messageFilters.Active(), Active: key == m.channels.active,
			Cursor: focused && index == selected,
		}, contentWidth))
	}
	if total == 0 {
		lines = append(lines, termtext.Fit(" (none open)", contentWidth))
	}
	if hint := sidebarHint(inks, contentWidth, rows, total); hint != "" {
		lines = append(widget.PadRows(lines, contentWidth, rows-1), hint)
	}
	lines = widget.PadRows(lines, contentWidth, rows)
	if len(lines) > rows {
		lines = lines[:rows]
	}

	return renderPane(m, chrome.PaneSpec{
		Icon:          chrome.PaneIcon(chrome.PaneChannels),
		Title:         "Channels · " + strconv.Itoa(m.channels.channelCount()),
		Content:       strings.Join(lines, "\n"),
		Width:         layout.sidebarWidth,
		ContentHeight: rows,
		Accent:        m.frameAccent(),
		Focused:       focused,
	})
}

// sidebarHint is the sidebar's last row: the key that opens a channel and
// what it does, both read from widget.KeyBindings. It shows only while every
// channel fits above it with a blank row to spare, so it never pushes one
// out of the window and sidebarRowAtMouse finds no channel on its row.
func sidebarHint(inks *chrome.SidebarInks, width, rows, total int) string {
	if rows < max(total, 1)+2 {
		return ""
	}
	binding, ok := widget.KeyBindingFor(channelPickerKeyHint)
	if !ok {
		return ""
	}
	return inks.Hint(binding.Keys, binding.Description, width)
}

// sidebarWindowStart is the first channel a sidebar of height rows draws so
// the highlighted channel stays on screen, centered the way the other lists
// are. sidebarRowAtMouse uses the same window, so a click lands on the
// channel the pane actually drew.
func sidebarWindowStart(total, height, selected int) int {
	return widget.ListWindowStart(selected, total, height)
}
