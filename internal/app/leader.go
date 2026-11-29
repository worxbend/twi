package app

import (
	tea "charm.land/bubbletea/v2"
)

// The space leader chord follows the AstroNvim convention: space starts a
// chord outside the composer, and the next key picks the action. Anything
// unbound simply cancels, so a stray space never leaves the shell in a mode
// the user has to escape from.
const (
	leaderSidebarRune       = 'e'
	leaderChannelPickerRune = 'c'
	leaderCloseChannelRune  = 'x'
	leaderInspectRune       = 'i'
	leaderActivityRune      = 'a'
)

// handleLeaderKey consumes the key following a pending space leader. It
// always clears the pending flag: a chord is exactly two keystrokes.
func handleLeaderKey(m shellModel, msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	m.leaderPending = false
	if msg.Text == "" || len([]rune(msg.Text)) != 1 {
		return m, nil
	}
	switch []rune(msg.Text)[0] {
	case leaderSidebarRune:
		toggleSidebar(&m)
		return m, nil
	case leaderChannelPickerRune:
		return m, openChannelPicker(&m)
	case leaderCloseChannelRune:
		closeChannel(&m, activeChannelName(m))
		return m, nil
	case leaderInspectRune:
		toggleInspect(&m)
		return m, nil
	case leaderActivityRune:
		toggleActivity(&m)
		m.after.clampScroll = true
		return m, nil
	}
	return m, nil
}

// isInsertRune reports whether a normal-mode key should move focus to the
// composer. vim's i/a/o all begin inserting text; the composer appends, so
// they are equivalent here.
func isInsertRune(r rune) bool {
	return r == 'i' || r == 'o' || r == 'a'
}

func toggleInspect(m *shellModel) {
	if m.overlays.active == overlayInspect {
		closeOverlay(m, overlayInspect)
	} else {
		openOverlay(m, overlayInspect)
	}
	m.after.clampScroll = true
}
