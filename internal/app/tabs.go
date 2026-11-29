package app

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

// switchToTab activates tab, closing any open overlay so the new screen
// isn't obscured, and kicks off that screen's data load the first time it's
// opened. Switching to the already-active tab is a no-op.
func (m shellModel) switchToTab(tab shellTab) (shellModel, tea.Cmd) {
	if m.activeTab == tab {
		return m, nil
	}
	m.closeOverlay(m.overlays.active)
	m.activeTab = tab
	m.after.clampScroll = true
	switch tab {
	case tabStreamInfo:
		return m, m.scheduleStreamInfoLoad()
	case tabMarkers:
		return m, m.scheduleMarkersLoad()
	}
	return m, nil
}

// tabBarLine renders the fixed one-row tab strip shown above the status
// line: one pill per entry in shellTabs, tagged with its Alt+<digit>
// shortcut, the active tab lit as a solid accent pill that shimmers with the
// shared frame clock, and the configured Twitch login plus active chat
// aligned on the right when space permits.
//
// The line is assembled as plain text first -- the same run tabAtMouse
// measures -- and then colored by cell spans via styleLineSpans, so the drawn
// layout and the hit-tested layout cannot drift apart. The active pill
// extends one cell into the surrounding separator spaces, which changes only
// background color, never glyphs.
func (m shellModel) tabBarLine(width int) string {
	if width <= 0 {
		return ""
	}
	tokens := m.tokens()
	username, channel := m.tabBarContextParts()
	context := strings.Join(nonEmptyStrings(username, channel), "  ")
	labels := m.tabBarLabelsForWidth(context, width)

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

	pillColor := tokens.Accent
	if colors := theme.SeamlessGradient(tokens.Accent, m.gradientEndColor(), 12); len(colors) > 0 {
		pillColor = colors[m.gradientPhase(len(colors))%len(colors)]
	}
	pill := run{
		foreground: theme.ContrastCorrectedForeground(tokens.OnAccent, pillColor, tokens.Text),
		background: pillColor,
		bold:       true,
	}

	var spans []lineSpan
	position := 1 // the run's leading space
	for _, label := range labels {
		labelWidth := termtext.Width(label)
		if strings.HasPrefix(label, "*") {
			start := max(position-1, 0)
			end := min(position+labelWidth+1, termtext.Width(plain))
			spans = append(spans, lineSpan{start: start, end: end, piece: pill})
		}
		position += labelWidth + 2
	}
	if contextStart >= 0 {
		contextWidth := termtext.Width(visibleContext)
		channelWidth := termtext.Width(channel)
		if channel != "" && contextWidth >= channelWidth {
			spans = append(spans, lineSpan{
				start: contextStart + contextWidth - channelWidth,
				end:   contextStart + contextWidth,
				piece: run{foreground: tokens.Text, background: tokens.Track, bold: true},
			})
		}
	}

	return styleLineSpans(plain, width, run{foreground: tokens.Muted, background: tokens.Track}, spans...)
}

// tabBarLabelsForWidth picks the tab label set tabBarLine draws at width,
// falling back from full labels to compact numbers to just the active tab as
// the row runs out of room. tabAtMouse measures the same run so its hit boxes
// cannot drift from what is drawn.
func (m shellModel) tabBarLabelsForWidth(context string, width int) []string {
	labels := m.tabBarLabels(false)
	if termtext.Width(" "+strings.Join(labels, "  "))+2+termtext.Width(context) > width {
		labels = m.tabBarLabels(true)
	}
	if termtext.Width(" "+strings.Join(labels, "  "))+2+termtext.Width(context) > width {
		labels = []string{m.activeTabMarker()}
	}
	return labels
}

// tabBarTabsForWidth is the plain-text projection of tabBarLabelsForWidth
// kept for tabAtMouse, which measures the run as a single string.
func (m shellModel) tabBarTabsForWidth(context string, width int) string {
	return " " + strings.Join(m.tabBarLabelsForWidth(context, width), "  ")
}

func (m shellModel) tabBarLabels(compact bool) []string {
	parts := make([]string, 0, len(shellTabs))
	for i, entry := range shellTabs {
		marker := ""
		if compact {
			if entry.tab == m.activeTab {
				marker = "*"
			}
		} else {
			marker = " "
			if entry.tab == m.activeTab {
				marker = "*"
			}
		}
		label := fmt.Sprintf("%s%d", marker, i+1)
		if !compact {
			label += ":" + entry.label
		}
		parts = append(parts, label)
	}
	return parts
}

func (m shellModel) activeTabMarker() string {
	for i, entry := range shellTabs {
		if entry.tab == m.activeTab {
			return fmt.Sprintf("*%d", i+1)
		}
	}
	return ""
}

func (m shellModel) activeTabLabel() string {
	return " " + m.activeTabMarker()
}

func (m shellModel) tabBarContextParts() (string, string) {
	username := sanitizeTabBarValue(m.settings.identity.Login)
	if username != "" {
		username = "@" + username
	}
	channel := strings.TrimPrefix(sanitizeTabBarValue(m.activeChannelName()), "#")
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
	value = strings.TrimSpace(value)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '\uFFFD'
		}
		return r
	}, value)
}

// shellTab is a top-level screen selectable from the tab bar. tabChat is the
// zero value so a freshly constructed model always starts on Chat.
type shellTab int

const (
	tabChat shellTab = iota
	tabStreamInfo
	tabMarkers
)

// shellTabs lists every tab in display/shortcut order: tab N is switched to
// with Alt+N (1-indexed to match the visible labels).
var shellTabs = []struct {
	tab   shellTab
	label string
}{
	{tab: tabChat, label: "Chat"},
	{tab: tabStreamInfo, label: "Stream Info"},
	{tab: tabMarkers, label: "Misc"},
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
