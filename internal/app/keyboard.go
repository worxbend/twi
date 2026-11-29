package app

import tea "charm.land/bubbletea/v2"

// handleRuneShortcut handles the single-character shortcuts of the chat view.
//
// Each is gated on where the focus is, because inside the composer these are
// ordinary characters in the message being typed. handled is false when the
// rune means nothing in the current focus, leaving the caller to treat it as
// text.
//
// This used to be nine consecutive `if` statements that each re-tested
// `m.focus == focusChat && len([]rune(msg.Text)) == 1` before comparing one rune.
// Testing the focus once and switching on the rune says the same thing, and
// adding a shortcut is now one case rather than another copy of the guard.
func (m *shellModel) handleRuneShortcut(r rune) (tea.Cmd, bool) {
	// "?" toggles help everywhere except in the composer, where it is an
	// ordinary character in the message being typed.
	if r == '?' && m.focus != focusComposer {
		m.helpExpanded = !m.helpExpanded
		m.after.clampScroll = true
		return nil, true
	}
	// Pane resizing works from the chat view and from the sidebar, because
	// the sidebar is the one pane whose own width these keys adjust;
	// everywhere else they act on the activity column.
	if m.focus == focusChat || m.focus == focusSidebar {
		switch r {
		case '<':
			resizeFocusedPane(m, -paneResizeStep)
			m.after.clampScroll = true
			return nil, true
		case '>':
			resizeFocusedPane(m, paneResizeStep)
			m.after.clampScroll = true
			return nil, true
		case '=':
			resetPaneWidths(m)
			m.after.clampScroll = true
			return nil, true
		}
	}
	// Everything below belongs to the chat view alone.
	if m.focus != focusChat {
		return nil, false
	}
	// The message-filter shortcuts are 1-4, and are looked up rather than
	// listed here so the filters stay defined in one place.
	if filter, ok := messageFilterForShortcutRune(r); ok {
		toggleActiveMessageFilter(m, filter)
		return nil, true
	}
	// i/o/a all enter the composer, matching vim's insert keys; the composer
	// has no cursor to position, so they differ only in muscle memory.
	if isInsertRune(r) {
		m.focus = focusComposer
		return nil, true
	}
	switch r {
	case ']':
		switchChannelBy(m, 1)
		return nil, true
	case '[':
		switchChannelBy(m, -1)
		return nil, true
	case '0':
		resetActiveMessageFilters(m)
		return nil, true
	case 'q':
		return tea.Quit, true
	case 'r':
		startReplyMode(m)
		return nil, true
	case 'j':
		selectReplyMessage(m, 1)
		return nil, true
	case 'k':
		selectReplyMessage(m, -1)
		return nil, true
	case 'K':
		toggleInspect( // K is vim's "show me more about this", which is exactly what the
			// inspect panel does. It replaces the old bare i, now an insert key.
			m)
		return nil, true
	}
	return nil, false
}

// handleAlwaysOnKey consumes the keys that must work no matter what is on
// screen: quitting, skipping the splash, switching tabs, and the three panel
// toggles. handled is false when the key was none of those, and the caller
// carries on with it.
//
// Its first few lines still run for every keypress, because disarming a
// pending ctrl+L confirmation is something any other key does.
func handleAlwaysOnKey(m *shellModel, msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool) {
	// Any key other than a second ctrl+L abandons a pending clear, so a
	// stray press cannot arm the confirmation and sit waiting for an
	// unrelated keystroke to trigger it later.
	if m.pendingClearChat && msg.String() != "ctrl+l" {
		m.pendingClearChat = false
	}
	switch {
	case msg.String() == "ctrl+c":
		return tea.Quit, true
	case splashActive(*m):
		m.frames.splashSkipped = true
		return nil, true
	}
	if msg.Mod.Contains(tea.ModAlt) {
		if tab, ok := tabForShortcutRune(msg.Code); ok {
			*m, cmd = switchToTab(*m, tab)
			return cmd, true
		}
	}
	switch msg.String() {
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
func routeKeyToOpenPanel(m shellModel, msg tea.KeyPressMsg) (shellModel, tea.Cmd, bool) {
	var (
		model shellModel
		cmd   tea.Cmd
	)
	panel, overlayOpen := overlayPanelFor(m.overlays.active)
	switch {
	case overlayOpen && panel.handleKey != nil:
		model, cmd = panel.handleKey(m, msg)
	case m.activeTab == tabStreamInfo:
		model, cmd = handleStreamInfoKey(m, msg)
	case m.activeTab == tabMarkers:
		model, cmd = handleStreamMarkersKey(m, msg)
	default:
		return m, nil, false
	}
	return model, cmd, true
}

// handleMentionKey lets the @mention strip claim tab, the arrows and esc, but
// only while it is actually offering completions, so those keys keep their
// normal meaning the rest of the time. It never produces a command.
func handleMentionKey(m *shellModel, msg tea.KeyPressMsg) (handled bool) {
	if len(mentionSuggestions(*m)) == 0 {
		return false
	}
	switch msg.String() {
	case "tab":
		if acceptMentionSuggestion(m) {
			return true
		}
	case "down":
		moveMentionSelection(m, 1)
		return true
	case "up":
		moveMentionSelection(m, -1)
		return true
	case "esc":
		if dismissMentionSuggestions(m) {
			return true
		}
	}
	return false
}

// handleKey routes one keypress.
//
// It is separated from Update because keyboard handling is by far the largest
// part of it -- the other twenty-odd message types are a handful of lines
// each -- and mixing the two made Update impossible to read as a whole.
//
// The order below is the precedence of the bindings, and it matters: keys
// that must work everywhere (quit, tab switching, the panel toggles) are
// consumed first, then an open overlay or a non-chat tab gets first refusal
// on what is left, and only then do the chat-view bindings apply.
func (m shellModel) handleKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	if cmd, handled := handleAlwaysOnKey(&m, msg); handled {
		return m, cmd
	}
	if model, cmd, handled := routeKeyToOpenPanel(m, msg); handled {
		return model, cmd
	}
	if handleMentionKey(&m, msg) {
		return m, nil
	}
	// The space leader chord is consumed before every other binding so a
	// pending leader can never be mistaken for a normal-mode key. It is
	// only ever armed outside the composer, where space is literal text.
	if m.leaderPending {
		return handleLeaderKey(m, msg)
	}
	if msg.String() == "space" && m.focus != focusComposer {
		m.leaderPending = true
		return m, nil
	}
	if m.focus == focusSidebar {
		if model, cmd, handled := handleSidebarKey(m, msg); handled {
			return model, cmd
		}
	}

	switch msg.String() {
	case "tab":
		cycleFocus(&m)
	case "pgup":
		scrollBy(&m, m.layout().chat.contentHeight)
	case "pgdown":
		scrollBy(&m, -m.layout().chat.contentHeight)
	case "ctrl+l":
		// Clearing discards the whole retained backlog for the channel
		// and cannot be undone. It is one keystroke, next to keys used
		// constantly, on a tool that is often running during a live
		// broadcast -- so it asks once. The leader chord for closing a
		// channel and the sidebar's explicit x are already deliberate
		// enough not to need this.
		if m.pendingClearChat {
			m.pendingClearChat = false
			clearLocalChat(&m)
			break
		}
		m.pendingClearChat = true
	case "ctrl+r":
		return m, requestReconnect(&m)
	case "backspace", "ctrl+h":
		if m.focus == focusComposer {
			activeChannelState(m).composer.backspaceDraft()
			resetMentionSelection(&m)
		}
	case "esc":
		// esc is "leave insert mode" first: from the composer it always
		// returns to the chat view, keeping the draft intact.
		if m.focus == focusComposer {
			m.focus = focusChat
			return m, nil
		}
		if m.overlays.active == overlayInspect {
			closeOverlay(&m, overlayInspect)
			m.after.clampScroll = true
			return m, nil
		}
		activeChannelState(m).composer.replyTo = nil
	case "up":
		if m.focus == focusChat {
			selectReplyMessage(&m, -1)
		}
	case "down":
		if m.focus == focusChat {
			selectReplyMessage(&m, 1)
		}
	case "ctrl+u":
		if m.focus == focusComposer {
			activeChannelState(m).composer.clearDraft()
		}
	case "enter":
		if m.focus == focusComposer {
			return queueComposerSend(m)
		}
	case "space":
		if m.focus == focusComposer {
			insertComposerText(&m, " ")
		}
	default:
		if msg.Text == "" {
			break
		}
		if len([]rune(msg.Text)) == 1 {
			if cmd, handled := m.handleRuneShortcut([]rune(msg.Text)[0]); handled {
				return m, cmd
			}
		}
		if m.focus == focusComposer {
			insertComposerText(&m, msg.Text)
			resetMentionSelection(&m)
		}
	}
	return m, nil
}
