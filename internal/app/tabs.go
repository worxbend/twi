package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/textsafe"
)

// switchToTab activates tab, closing any open overlay so the new screen
// isn't obscured, and kicks off that screen's data load the first time it's
// opened. Switching to the already-active tab is a no-op.
func switchToTab(m *shellModel, tab shellTab) tea.Cmd {
	if m.activeTab == tab {
		return nil
	}
	closeOverlay(m, m.overlays.active)
	m.activeTab = tab
	m.after.clampScroll = true
	if spec, ok := tabSpecFor(tab); ok && spec.onActivate != nil {
		return spec.onActivate(m)
	}
	return nil
}

// tabBarLine renders the fixed one-row tab strip above the status line: one
// pill per entry in shellTabs, numbered with its Alt+<digit> shortcut, the
// active one solid accent and bold, and an identity chip with the configured
// Twitch login and the active chat on the right. tabAtMouse hit-tests the
// same chrome.LayoutTabBar result, so the drawn and clickable pills agree.
func tabBarLine(m shellModel, width int) string {
	if width <= 0 {
		return ""
	}
	bar := tabBarFor(m)
	return chrome.RenderTabBar(bar, chrome.LayoutTabBar(bar, width), tokens(m), m.theme.focus.pillFG)
}

// shellTabLabels is the tab bar's label per entry of shellTabs.
var shellTabLabels = func() []string {
	labels := make([]string, len(shellTabs))
	for index, entry := range shellTabs {
		labels[index] = entry.label
	}
	return labels
}()

// tabBarFor is the tab bar as chrome draws it: the labels, the active tab
// and the display-safe identity.
func tabBarFor(m shellModel) chrome.TabBar {
	active := 0
	for index, entry := range shellTabs {
		if entry.tab == m.activeTab {
			active = index
		}
	}
	user, channel := tabBarContextParts(m)
	return chrome.TabBar{Labels: shellTabLabels, Active: active, User: user, Channel: channel}
}

func tabBarContextParts(m shellModel) (string, string) {
	username := sanitizeTabBarValue(m.settings.identity.Login)
	if username != "" {
		username = "@" + username
	}
	channel := strings.TrimPrefix(sanitizeTabBarValue(activeChannelName(m)), "#")
	if channel != "" {
		channel = "#" + channel
	}
	return username, channel
}

func sanitizeTabBarValue(value string) string {
	return textsafe.Display(strings.TrimSpace(value))
}

// shellTab is a top-level screen selectable from the tab bar. tabChat is the
// zero value so a freshly constructed model always starts on Chat.
type shellTab int

const (
	tabChat shellTab = iota
	tabStreamInfo
	tabMarkers
)

// shellTabSpec is one top-level tab's entry in the registry: its tab-bar
// label, whether it replaces the chat body, its footer key context, and the
// lifecycle, keyboard, paste, and view callbacks routed to it while active.
type shellTabSpec struct {
	tab         shellTab
	label       string
	fullBody    bool
	keyContext  widget.KeyContext
	onActivate  func(*shellModel) tea.Cmd
	handleKey   func(*shellModel, tea.KeyPressMsg) tea.Cmd
	handlePaste func(*shellModel, string) tea.Cmd
	view        func(shellModel, shellLayout) string
}

// shellTabs lists every tab in display/shortcut order: tab N is switched to
// with Alt+N (1-indexed to match the visible labels).
var shellTabs = []shellTabSpec{
	{tab: tabChat, label: "Chat"},
	{tab: tabStreamInfo, label: "Stream Info", fullBody: true, keyContext: widget.KeyContextStreamInfo},
	{tab: tabMarkers, label: "Misc", fullBody: true},
}

// tabSpecFor returns the full registry entry for tab (mirroring overlayPanelFor
// so callbacks do not form a package-level var init cycle).
func tabSpecFor(tab shellTab) (shellTabSpec, bool) {
	for _, spec := range shellTabs {
		if spec.tab != tab {
			continue
		}
		switch tab {
		case tabChat:
			spec.handlePaste = pasteIntoChatComposer
		case tabStreamInfo:
			spec.onActivate, spec.handleKey, spec.view = scheduleStreamInfoLoad, handleStreamInfoKey, streamInfoView
			spec.handlePaste = func(m *shellModel, s string) tea.Cmd {
				return pasteIfEditing(m.streamInfo.editing, &m.streamInfo.editor, s)
			}
		case tabMarkers:
			spec.onActivate, spec.handleKey, spec.view = scheduleMarkersLoad, handleStreamMarkersKey, streamMarkersView
			spec.handlePaste = func(m *shellModel, s string) tea.Cmd { return pasteIfEditing(m.markers.editing, &m.markers.editor, s) }
		}
		return spec, true
	}
	return shellTabSpec{}, false
}

func pasteIntoChatComposer(m *shellModel, content string) tea.Cmd {
	if m.focus == focusComposer {
		insertComposerText(m, content)
		resetMentionSelection(m)
	}
	return nil
}

func pasteIfEditing(editing bool, editor *widget.LineEditor, content string) tea.Cmd {
	if editing {
		editor.Insert(content)
	}
	return nil
}

// tabForShortcutRune maps an Alt+<digit> keypress to the tab it selects.
// Bubble Tea (and most terminals) cannot distinguish Ctrl+1/Ctrl+2 from a
// plain "1"/"2" keypress, so tab switching uses Alt+<digit> instead - the
// combination terminals reliably report as a distinct, non-conflicting key.
func tabForShortcutRune(r rune) (shellTab, bool) {
	if r < '1' || r > '9' {
		return 0, false
	}
	index := int(r - '1')
	if index >= len(shellTabs) {
		return 0, false
	}
	return shellTabs[index].tab, true
}
