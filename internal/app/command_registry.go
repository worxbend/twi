package app

import (
	"fmt"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/twitch"
)

// commandPaletteAction names a palette command. The palette's search matches
// it along with the title, shortcut, note and keywords.
type commandPaletteAction string

// commandPaletteCommand is one palette row and what choosing it does. Adding
// a command is one row in the registry below: run carries the action, so no
// separate switch has to learn about it.
type commandPaletteCommand struct {
	action   commandPaletteAction
	title    string
	shortcut string
	// note is a state the row shows beside its key, such as "active".
	note     string
	keywords []string
	// channel is the channel a switch row opens, and "" on every other row.
	channel string
	// run applies the command to the shell, which the palette has already
	// closed, and returns the command it starts, if any.
	run func(*shellModel) tea.Cmd
}

// paletteRun adapts a shell action that starts no command into a run.
func paletteRun(action func(*shellModel)) func(*shellModel) tea.Cmd {
	return func(m *shellModel) tea.Cmd {
		action(m)
		return nil
	}
}

// paletteRelayout is paletteRun for an action that changes how much room the
// chat pane has, so the scroll offset is clamped to the new height after it.
func paletteRelayout(action func(*shellModel)) func(*shellModel) tea.Cmd {
	return func(m *shellModel) tea.Cmd {
		action(m)
		m.after.clampScroll = true
		return nil
	}
}

// staticPaletteCommands returns the palette rows that do not depend on the
// shell's state, in the order the palette lists them. Each shortcut must name
// a key in widget.KeyBindings; TestPaletteShortcutsAreDocumented fails otherwise.
//
// sync.Once builds the table on first use because a package-level var
// initializer cannot: several runs open or close an overlay, the overlay
// registry reaches the palette's key handler, and that handler reads this
// table, which Go rejects as an initialization cycle.
var (
	staticPaletteOnce sync.Once
	staticPaletteRows []commandPaletteCommand
)

func staticPaletteCommands() []commandPaletteCommand {
	staticPaletteOnce.Do(func() { staticPaletteRows = newStaticPaletteCommands() })
	return staticPaletteRows
}

func newStaticPaletteCommands() []commandPaletteCommand {
	return []commandPaletteCommand{
		{action: "focus_composer", title: "Focus composer", shortcut: "tab", keywords: []string{"message", "input", "draft"}, run: paletteRun(func(m *shellModel) { m.focus = focusComposer })},
		{action: "focus_chat", title: "Focus chat", shortcut: "tab", keywords: []string{"messages", "timeline"}, run: paletteRun(func(m *shellModel) { m.focus = focusChat })},
		{action: "start_reply", title: "Reply to selected message", shortcut: "r", keywords: []string{"reply", "selected", "latest"}, run: paletteRun(startReplyMode)},
		{action: "cancel_reply", title: "Cancel reply mode", shortcut: "esc", keywords: []string{"reply", "clear", "cancel"}, run: paletteRun(func(m *shellModel) { activeChannelState(*m).composer.replyTo = nil })},
		{action: "toggle_inspect", title: "Toggle inspect panel", shortcut: "K", keywords: []string{"inspect", "panel", "diagnostics"}, run: paletteRun(toggleInspect)},
		{action: "copy_message_text", title: "Copy message text", shortcut: "y", keywords: []string{"copy", "clipboard", "yank", "message", "text", "inspect"}, run: func(m *shellModel) tea.Cmd { return copySelectedMessage(m, widget.CopyTargetText) }},
		{action: "copy_message_author", title: "Copy author login", shortcut: "Y", keywords: []string{"copy", "clipboard", "yank", "author", "login", "user", "username", "inspect"}, run: func(m *shellModel) tea.Cmd { return copySelectedMessage(m, widget.CopyTargetAuthor) }},
		{action: "copy_message_link", title: "Copy message link", shortcut: "u", keywords: []string{"copy", "clipboard", "yank", "link", "url", "inspect"}, run: func(m *shellModel) tea.Cmd { return copySelectedMessage(m, widget.CopyTargetLink) }},
		{action: "open_channel", title: "Open channel", shortcut: channelPickerKeyHint, keywords: []string{"channel", "channels", "join", "open", "follow", "follows"}, run: openChannelPicker},
		{action: "close_channel", title: "Close current channel", shortcut: "space x", keywords: []string{"channel", "close", "leave", "part"}, run: func(m *shellModel) tea.Cmd { return closeChannel(m, activeChannelName(*m)) }},
		{action: "toggle_sidebar", title: "Toggle channel sidebar", shortcut: "space e", keywords: []string{"channel", "sidebar", "list", "panel"}, run: paletteRun(toggleSidebar)},
		// Pane visibility and sizing. Chat competes with the activity column
		// for horizontal room, so the palette exposes both the toggle and the
		// resize rather than leaving them key-only.
		{action: "toggle_activity", title: "Toggle activity column", shortcut: "space a", keywords: []string{"activity", "log", "events", "raids", "subs", "panel", "hide", "show"}, run: paletteRelayout(toggleActivity)},
		{action: "widen_chat", title: "Widen chat", shortcut: "<", keywords: []string{"pane", "resize", "wider", "chat", "messages", "activity", "narrow"}, run: paletteRelayout(func(m *shellModel) { resizeActivity(m, -paneResizeStep) })},
		{action: "narrow_chat", title: "Narrow chat", shortcut: ">", keywords: []string{"pane", "resize", "narrower", "chat", "messages", "activity", "wider"}, run: paletteRelayout(func(m *shellModel) { resizeActivity(m, paneResizeStep) })},
		{action: "reset_panes", title: "Reset pane sizes", shortcut: "=", keywords: []string{"pane", "resize", "reset", "default", "auto", "layout"}, run: paletteRelayout(resetPaneWidths)},
		{action: "toggle_help", title: "Toggle help panel", shortcut: "?", keywords: []string{"help", "panel"}, run: paletteRelayout(func(m *shellModel) { m.helpExpanded = !m.helpExpanded })},
		{action: "next_channel", title: "Next channel", shortcut: "]", keywords: []string{"channel", "switch"}, run: paletteRun(func(m *shellModel) { switchChannelBy(m, 1) })},
		{action: "previous_channel", title: "Previous channel", shortcut: "[", keywords: []string{"channel", "switch"}, run: paletteRun(func(m *shellModel) { switchChannelBy(m, -1) })},
		{action: "reconnect", title: "Reconnect chat", shortcut: "ctrl+r", keywords: []string{"connection", "irc", "retry"}, run: requestReconnect},
		{action: "reset_filters", title: "Reset message filters", shortcut: "0", keywords: []string{"filter", "filters", "all", "reset", "clear"}, run: paletteRun(resetActiveMessageFilters)},
		// ctrl+l asks before it clears; this row does not. Finding the row
		// and pressing enter is already the deliberate second step that the
		// confirmation adds to a single keystroke.
		{action: "clear_local", title: "Clear local chat", shortcut: "ctrl+l", keywords: []string{"history", "messages", "local"}, run: paletteRun(clearLocalChat)},
		{action: "page_up", title: "Scroll page up", shortcut: "pgup", keywords: []string{"scroll", "history"}, run: paletteRun(func(m *shellModel) { scrollBy(m, m.layout().chat.contentHeight) })},
		{action: "page_down", title: "Scroll page down", shortcut: "pgdn", keywords: []string{"scroll", "latest"}, run: paletteRun(func(m *shellModel) { scrollBy(m, -m.layout().chat.contentHeight) })},
		// These reach keys that were previously in no discoverable surface:
		// the emote picker, the theme page, and the four display toggles were
		// reachable only by already knowing the key.
		{action: "open_emotes", title: "Open emote picker", shortcut: "ctrl+e", keywords: []string{"emote", "emotes", "emoji", "picker", "insert"}, run: paletteRun(toggleEmotePicker)},
		{action: "open_theme", title: "Choose a theme", shortcut: "ctrl+t", keywords: []string{"theme", "themes", "colors", "colour", "palette", "appearance"}, run: paletteRun(toggleThemeSettings)},
		{action: "cycle_layout", title: "Change message layout", shortcut: "ctrl+g", keywords: []string{"layout", "grouped", "inline", "compact", "display"}, run: cycleMessageLayout},
		{action: "cycle_badges", title: "Change badge display", shortcut: "ctrl+b", keywords: []string{"badge", "badges", "glyph", "text", "display"}, run: cycleBadgeMode},
		{action: "toggle_emote_highlight", title: "Toggle emote highlighting", shortcut: "ctrl+y", keywords: []string{"emote", "highlight", "chip", "display"}, run: toggleEmoteHighlight},
		{action: "toggle_full_names", title: "Toggle full usernames", shortcut: "ctrl+n", keywords: []string{"username", "login", "display", "names"}, run: toggleFullUsername},
		{action: "quit", title: "Quit", shortcut: "q / ctrl+c", keywords: []string{"exit"}, run: func(*shellModel) tea.Cmd { return tea.Quit }},
	}
}

// commandPaletteCommands is every palette row for the shell's current state:
// the static rows, one row per message filter, then one per open channel.
func commandPaletteCommands(m shellModel) []commandPaletteCommand {
	static := staticPaletteCommands()
	channels := m.channels.channelNames()
	commands := make([]commandPaletteCommand, 0, len(static)+len(timeline.MessageFilterDefinitions)+len(channels))
	commands = append(commands, static...)
	commands = appendFilterPaletteCommands(commands, activeChannelState(m).messageFilters)
	return appendChannelPaletteCommands(commands, channels, activeChannelName(m))
}

// appendFilterPaletteCommands appends a toggle row per message filter, titled
// by whether filters has it on.
func appendFilterPaletteCommands(commands []commandPaletteCommand, filters timeline.MessageFilterSet) []commandPaletteCommand {
	for _, def := range timeline.MessageFilterDefinitions {
		title, note := "Filter "+def.Label, ""
		if filters.Enabled(def.Filter) {
			title, note = "Stop filtering "+def.Label, "active"
		}
		filter := def.Filter
		commands = append(commands, commandPaletteCommand{
			action:   "toggle_filter",
			title:    title,
			shortcut: def.Shortcut,
			note:     note,
			keywords: append([]string{"filter", "filters", "messages", "local"}, def.Keywords...),
			run:      paletteRun(func(m *shellModel) { toggleActiveMessageFilter(m, filter) }),
		})
	}
	return commands
}

// appendChannelPaletteCommands appends a switch row per open channel. The
// active channel's row is noted "active".
func appendChannelPaletteCommands(commands []commandPaletteCommand, channels []string, active string) []commandPaletteCommand {
	activeKey := twitch.ChannelKey(active)
	for _, channel := range channels {
		note := ""
		if twitch.ChannelKey(channel) == activeKey {
			note = "active"
		}
		commands = append(commands, commandPaletteCommand{
			action:   "switch_channel",
			title:    fmt.Sprintf("Switch to #%s", channel),
			note:     note,
			keywords: []string{"channel", "switch", channel},
			channel:  channel,
			run:      paletteRun(func(m *shellModel) { switchChannel(m, channel) }),
		})
	}
	return commands
}
