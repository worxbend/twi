package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"
)

func fitLine(value string, width int) string {
	if width <= 0 {
		return ""
	}

	var builder strings.Builder
	used := 0
	graphemes := uniseg.NewGraphemes(value)
	for graphemes.Next() {
		cluster := graphemes.Str()
		clusterWidth := uniseg.StringWidth(cluster)
		if used+clusterWidth > width {
			break
		}
		builder.WriteString(cluster)
		used += clusterWidth
	}
	if used < width {
		builder.WriteString(strings.Repeat(" ", width-used))
	}
	return builder.String()
}

func messageFilterForShortcutRune(r rune) (messageFilter, bool) {
	for _, def := range messageFilterDefinitions {
		if def.shortcut == string(r) {
			return def.filter, true
		}
	}
	return 0, false
}

func (m *shellModel) toggleActiveMessageFilter(filter messageFilter) tea.Cmd {
	m.activeChannelState().messageFilters.toggle(filter)
	m.clampScroll()
	return m.asyncAssetCommand()
}

func (m *shellModel) resetActiveMessageFilters() tea.Cmd {
	state := m.activeChannelState()
	if !state.messageFilters.active() {
		return nil
	}
	state.messageFilters.reset()
	m.clampScroll()
	return m.asyncAssetCommand()
}

func (m *shellModel) scrollBy(delta int) {
	if delta == 0 {
		return
	}
	m.activeChannelState().scrollOffset += delta
	m.clampScroll()
}

func (m *shellModel) clampScroll() {
	active := m.activeChannelState()
	if active.scrollOffset <= 0 {
		// maxScrollOffset is never negative, so the live tail needs no
		// backlog row count: skipping it keeps per-message cost flat.
		active.scrollOffset = 0
		return
	}
	active.scrollOffset = min(active.scrollOffset, m.maxScrollOffset())
}

func (m shellModel) maxScrollOffset() int {
	layout := m.layout()
	visible := layout.chatContentHeight
	total := m.chatRowCount(layout)
	if visible <= 0 || total <= visible {
		return 0
	}
	return total - visible
}

// insertComposerText appends typed or pasted text to the composer.
//
// A bracketed paste arrives as one burst of runes and can carry line breaks
// and more text than Twitch will accept. The transport already refuses to put
// a line break on the wire, but silently sending only part of what the
// composer shows is its own surprise, so both are resolved here where the
// user can still see and edit the result: breaks collapse to spaces, and the
// text stops at Twitch's limit rather than being trimmed later.
func (m *shellModel) insertComposerText(text string) {
	state := m.activeChannelState()
	if state.appendDraft(text) {
		state.sendFeedback = draftCappedFeedback
	}
}

// visibleRows returns the height-row window of rows ending scrollOffset rows
// above the bottom. The window math is chatWindowStart's, shared so the
// renderer and the mouse hit-tester cannot drift apart.
func visibleRows(rows []string, height, scrollOffset int) []string {
	if height <= 0 || len(rows) == 0 {
		return nil
	}
	if len(rows) <= height {
		return rows
	}

	start := chatWindowStart(len(rows), height, scrollOffset)
	return rows[start : start+height]
}

func fitBlock(value string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(value, "\n")
	out := padPaneLines(lines, width, height)
	return strings.Join(out, "\n")
}
