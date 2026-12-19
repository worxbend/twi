package app

import (
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
)

// handleRuneShortcut handles the single-character shortcuts of the chat view.
// Each is gated on focus, because inside the composer these are ordinary text.
func handleRuneShortcut(m *shellModel, r rune) (tea.Cmd, bool) {
	if r == '?' && m.focus != focusComposer {
		m.helpExpanded = !m.helpExpanded
		m.after.clampScroll = true
		return nil, true
	}
	if handlePaneResizeRune(m, r) {
		return nil, true
	}
	if m.focus != focusChat {
		return nil, false
	}
	if filter, ok := timeline.MessageFilterForShortcutRune(r); ok {
		toggleActiveMessageFilter(m, filter)
		return nil, true
	}
	// i/o/a enter the composer, matching vim's insert keys.
	if isInsertRune(r) {
		m.focus = focusComposer
		return nil, true
	}
	return handleChatViewRune(m, r)
}

// handlePaneResizeRune handles pane resizing from the chat view and from the
// sidebar, because the sidebar is the one pane whose own width these keys
// adjust; everywhere else they act on the activity column.
func handlePaneResizeRune(m *shellModel, r rune) bool {
	if m.focus != focusChat && m.focus != focusSidebar {
		return false
	}
	switch r {
	case '<':
		resizeFocusedPane(m, -paneResizeStep)
	case '>':
		resizeFocusedPane(m, paneResizeStep)
	case '=':
		resetPaneWidths(m)
	default:
		return false
	}
	m.after.clampScroll = true
	return true
}

func handleChatViewRune(m *shellModel, r rune) (tea.Cmd, bool) {
	switch r {
	case ']':
		switchChannelBy(m, 1)
	case '[':
		switchChannelBy(m, -1)
	case '0':
		resetActiveMessageFilters(m)
	case 'q':
		return tea.Quit, true
	case 'r':
		startReplyMode(m)
	case 'j':
		selectReplyMessage(m, 1)
	case 'k':
		selectReplyMessage(m, -1)
	case 'K':
		// K is vim's "show me more about this", which is exactly what the
		// inspect panel does. It replaces the old bare i, now an insert key.
		toggleInspect(m)
	case 'y':
		return copySelectedMessage(m, widget.CopyTargetText), true
	case 'Y':
		return copySelectedMessage(m, widget.CopyTargetAuthor), true
	case 'u':
		return copySelectedMessage(m, widget.CopyTargetLink), true
	default:
		return nil, false
	}
	return nil, true
}

// handleAlwaysOnKey consumes the keys that work on every screen (quit, splash
// skip, tab switching, panel/display toggles) and disarms any pending ctrl+L.
func handleAlwaysOnKey(m *shellModel, msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool) {
	key := msg.String()
	// Any key other than a second ctrl+L abandons a pending clear.
	if m.pendingClearChat && key != "ctrl+l" {
		m.pendingClearChat = false
	}
	switch {
	case key == "ctrl+c":
		return tea.Quit, true
	case splashActive(*m):
		m.frames.splashSkipped = true
		return nil, true
	}
	if msg.Mod.Contains(tea.ModAlt) {
		if tab, ok := tabForShortcutRune(msg.Code); ok {
			return switchToTab(m, tab), true
		}
	}
	switch key {
	case "ctrl+p":
		toggleCommandPalette(m)
		return nil, true
	case "ctrl+e":
		toggleEmotePicker(m)
		return nil, true
	case "ctrl+t":
		toggleThemeSettings(m)
		return nil, true
	}
	if toggled, save := handleDisplayToggleKey(m, msg); toggled {
		return save, true
	}
	return nil, false
}

// routeKeyToOpenPanel hands the key to whichever overlay or full-screen tab
// currently owns the keyboard. An open overlay that takes keys comes first;
// the inspect panel takes none, so its keys reach the tab below it.
func routeKeyToOpenPanel(m *shellModel, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if panel, overlayOpen := overlayPanelFor(m.overlays.active); overlayOpen && panel.handleKey != nil {
		return panel.handleKey(m, msg), true
	}
	if spec, ok := tabSpecFor(m.activeTab); ok && spec.handleKey != nil {
		return spec.handleKey(m, msg), true
	}
	return nil, false
}

// handleMentionKey lets the @mention strip claim tab, arrows and esc while it
// is offering completions.
func handleMentionKey(m *shellModel, msg tea.KeyPressMsg) (handled bool) {
	if len(mentionSuggestions(*m)) == 0 {
		return false
	}
	switch msg.String() {
	case "tab":
		return acceptMentionSuggestion(m)
	case "down":
		moveMentionSelection(m, 1)
		return true
	case "up":
		moveMentionSelection(m, -1)
		return true
	case "esc":
		return dismissMentionSuggestions(m)
	}
	return false
}

func handleEscapeKey(m *shellModel) {
	// esc leaves insert mode first, keeping the draft intact.
	if m.focus == focusComposer {
		m.focus = focusChat
		return
	}
	if m.overlays.active == overlayInspect {
		closeOverlay(m, overlayInspect)
		m.after.clampScroll = true
		return
	}
	activeChannelState(*m).composer.replyTo = nil
}

func handleComposerKey(m *shellModel, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.focus != focusComposer {
		return nil, false
	}
	switch msg.String() {
	case "enter":
		return queueComposerSend(m), true
	case "up":
		if activeChannelState(*m).composer.historyPrev() {
			resetMentionSelection(m)
		}
		return nil, true
	case "down":
		if activeChannelState(*m).composer.historyNext() {
			resetMentionSelection(m)
		}
		return nil, true
	}
	state := activeChannelState(*m)
	handled, capped := state.composer.handleKey(msg)
	if !handled {
		return nil, false
	}
	if capped {
		state.composer.notice = draftCappedNotice(m.frames.lastFrameAt)
	}
	resetMentionSelection(m)
	return nil, true
}

func handleChatNavigationKey(m *shellModel, key string) (tea.Cmd, bool) {
	switch key {
	case "tab":
		cycleFocus(m)
	case "pgup":
		scrollBy(m, m.layout().chat.contentHeight)
	case "pgdown":
		scrollBy(m, -m.layout().chat.contentHeight)
	case "ctrl+l":
		// Clearing discards the channel's retained backlog, so it asks once.
		if m.pendingClearChat {
			m.pendingClearChat = false
			clearLocalChat(m)
			break
		}
		m.pendingClearChat = true
	case "ctrl+r":
		return requestReconnect(m), true
	case "esc":
		handleEscapeKey(m)
	case "up":
		if m.focus != focusChat {
			return nil, false
		}
		selectReplyMessage(m, -1)
	case "down":
		if m.focus != focusChat {
			return nil, false
		}
		selectReplyMessage(m, 1)
	default:
		return nil, false
	}
	return nil, true
}

// handleKey routes one keypress in precedence order: always-on bindings, open
// overlay or non-chat tab, @mention completions, leader chord, sidebar, then
// chat navigation, composer keys, and single-rune shortcuts.
func handleKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	if cmd, handled := handleAlwaysOnKey(m, msg); handled {
		return cmd
	}
	if cmd, handled := routeKeyToOpenPanel(m, msg); handled {
		return cmd
	}
	if handleMentionKey(m, msg) {
		return nil
	}
	// The space leader chord is consumed before every other binding so a
	// pending leader can never be mistaken for a normal-mode key. It is
	// only ever armed outside the composer, where space is literal text.
	if m.leaderPending {
		return handleLeaderKey(m, msg)
	}
	key := msg.String()
	if key == "space" && m.focus != focusComposer {
		m.leaderPending = true
		return nil
	}
	if m.focus == focusSidebar {
		if cmd, handled := handleSidebarKey(m, msg); handled {
			return cmd
		}
	}
	if cmd, handled := handleChatNavigationKey(m, key); handled {
		return cmd
	}
	if cmd, handled := handleComposerKey(m, msg); handled {
		return cmd
	}
	if msg.Text == "" {
		return nil
	}
	if r, size := utf8.DecodeRuneInString(msg.Text); size == len(msg.Text) {
		if cmd, handled := handleRuneShortcut(m, r); handled {
			return cmd
		}
	}
	return nil
}
