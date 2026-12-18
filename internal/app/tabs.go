package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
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

// tabBarLine renders the fixed one-row tab strip shown above the status
// line: one pill per entry in shellTabs, tagged with its Alt+<digit>
// shortcut, the active tab lit as a solid accent pill that shimmers with the
// shared frame clock, and the configured Twitch login plus active chat
// aligned on the right when space permits.
//
// The line is assembled as plain text first -- the same run tabAtMouse
// measures -- and then colored by cell spans via widget.StyleLineSpans, so
// the drawn layout and the hit-tested layout cannot drift apart. The active
// pill extends one cell into the surrounding separator spaces, which changes
// only background color, never glyphs.
func tabBarLine(m shellModel, width int) string {
	if width <= 0 {
		return ""
	}
	tokens := tokens(m)
	username, channel := tabBarContextParts(m)
	context := strings.Join(nonEmptyStrings(username, channel), "  ")
	labels := tabBarLabelsForWidth(m, context, width)

	plain := " " + strings.Join(labels, "  ")
	available := width - termtext.Width(plain)
	contextStart := -1
	visibleContext := ""
	if context != "" && available > 0 {
		contextWidth := available
		if available > 2 {
			contextWidth -= 2
		}
		visibleContext = tabBarContextForWidth(username, channel, contextWidth)
		gap := available - termtext.Width(visibleContext)
		contextStart = termtext.Width(plain) + gap
		plain += strings.Repeat(" ", gap) + visibleContext
	}

	phase := gradientPhase(m, focusGradientSteps)
	pill := widget.Run{Foreground: m.theme.focus.pillFG[phase], Background: m.theme.focus.colors[phase], Bold: true}

	var spans []widget.LineSpan
	position := 1 // the run's leading space
	for _, label := range labels {
		labelWidth := termtext.Width(label)
		if strings.HasPrefix(label, "*") {
			start := max(position-1, 0)
			end := min(position+labelWidth+1, termtext.Width(plain))
			spans = append(spans, widget.LineSpan{Start: start, End: end, Piece: pill})
		}
		position += labelWidth + 2
	}
	if contextStart >= 0 {
		contextWidth := termtext.Width(visibleContext)
		channelWidth := termtext.Width(channel)
		if channel != "" && contextWidth >= channelWidth {
			spans = append(spans, widget.LineSpan{
				Start: contextStart + contextWidth - channelWidth,
				End:   contextStart + contextWidth,
				Piece: widget.Run{Foreground: tokens.Text, Background: tokens.Track, Bold: true},
			})
		}
	}

	return widget.StyleLineSpans(plain, width, widget.Run{Foreground: tokens.Muted, Background: tokens.Track}, spans...)
}

// tabBarLabelsForWidth picks the tab label set tabBarLine draws at width,
// falling back from full labels to compact numbers to just the active tab as
// the row runs out of room. tabAtMouse measures the same run so its hit boxes
// cannot drift from what is drawn.
func tabBarLabelsForWidth(m shellModel, context string, width int) []string {
	labels := tabBarLabels(m, false)
	if termtext.Width(" "+strings.Join(labels, "  "))+2+termtext.Width(context) > width {
		labels = tabBarLabels(m, true)
	}
	if termtext.Width(" "+strings.Join(labels, "  "))+2+termtext.Width(context) > width {
		labels = []string{activeTabMarker(m)}
	}
	return labels
}

// tabBarTabsForWidth is the plain-text projection of tabBarLabelsForWidth
// kept for tabAtMouse, which measures the run as a single string.
func tabBarTabsForWidth(m shellModel, context string, width int) string {
	return " " + strings.Join(tabBarLabelsForWidth(m, context, width), "  ")
}

func tabBarLabels(m shellModel, compact bool) []string {
	parts := make([]string, 0, len(shellTabs))
	for i, entry := range shellTabs {
		marker := " "
		if compact {
			marker = ""
		}
		if entry.tab == m.activeTab {
			marker = "*"
		}
		label := fmt.Sprintf("%s%d", marker, i+1)
		if !compact {
			label += ":" + entry.label
		}
		parts = append(parts, label)
	}
	return parts
}

func activeTabMarker(m shellModel) string {
	for i, entry := range shellTabs {
		if entry.tab == m.activeTab {
			return fmt.Sprintf("*%d", i+1)
		}
	}
	return ""
}

func activeTabLabel(m shellModel) string {
	return " " + activeTabMarker(m)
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

// nonEmptyStrings returns the values that are not blank, trimmed.
func nonEmptyStrings(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func tabBarContextForWidth(username, channel string, width int) string {
	if width <= 0 {
		return ""
	}
	channelWidth := termtext.Width(channel)
	if channelWidth >= width {
		return strings.TrimRight(termtext.Take(channel, width), " ")
	}
	if username == "" {
		return channel
	}
	usernameWidth := width - channelWidth - 2
	if usernameWidth <= 0 {
		return channel
	}
	return strings.TrimRight(termtext.Take(username, usernameWidth), " ") + "  " + channel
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
