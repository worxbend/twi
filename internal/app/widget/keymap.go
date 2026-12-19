package widget

// KeyBinding is one documented key and what it does.
//
// The help footer, the expanded help overlay, and the command palette were
// three separately maintained lists, and they had already drifted: ctrl+e
// opens the emote picker dozens of times a session and appeared in none of
// them, discoverable only by reading the README. This table is the single
// source the generated surfaces read from, and keymap_coverage_test.go fails
// when a key is handled in Update without appearing here.
type KeyBinding struct {
	// Keys is the binding as a user would type it ("ctrl+e", "space c").
	Keys string
	// Description is the sentence used in expanded help and the palette.
	Description string
	// Group orders bindings within the expanded help.
	Group KeyGroup
	// Context is the surface the binding works on. Global bindings fill the
	// help; the others fill the footer while their surface has the keys.
	Context KeyContext
}

type KeyGroup int

// KeyContext names a surface with keys of its own.
type KeyContext int

const (
	KeyContextGlobal KeyContext = iota
	KeyContextSidebar
	KeyContextStreamInfo
	KeyContextPicker
	KeyContextInspect
	KeyContextComposer
)

const (
	KeyGroupChat KeyGroup = iota
	KeyGroupChannels
	KeyGroupView
	KeyGroupDisplay
	KeyGroupSession
)

// KeyBindings is the whole documented keymap, in the order help presents it.
var KeyBindings = []KeyBinding{
	{Keys: "i/o", Description: "compose", Group: KeyGroupChat},
	{Keys: "esc", Description: "back to chat", Group: KeyGroupChat},
	{Keys: "j/k", Description: "select message", Group: KeyGroupChat},
	{Keys: "pgup/pgdn", Description: "scroll", Group: KeyGroupChat},
	{Keys: "r", Description: "reply", Group: KeyGroupChat},
	{Keys: "K", Description: "inspect", Group: KeyGroupChat},
	{Keys: "y", Description: "copy text", Group: KeyGroupChat},
	{Keys: "Y", Description: "copy author", Group: KeyGroupChat},
	{Keys: "u", Description: "copy link", Group: KeyGroupChat},
	{Keys: "@+tab", Description: "complete name", Group: KeyGroupChat},
	{Keys: "ctrl+e", Description: "emotes", Group: KeyGroupChat},

	{Keys: "space e", Description: "channel sidebar", Group: KeyGroupChannels},
	{Keys: "space c", Description: "open channel", Group: KeyGroupChannels},
	{Keys: "space x", Description: "close channel", Group: KeyGroupChannels},
	{Keys: "space a", Description: "activity column", Group: KeyGroupChannels},
	{Keys: "space i", Description: "inspect", Group: KeyGroupChannels},
	{Keys: "[/]", Description: "switch", Group: KeyGroupChannels},

	{Keys: "1-4", Description: "filters", Group: KeyGroupView},
	{Keys: "0", Description: "reset filters", Group: KeyGroupView},
	{Keys: "alt+1/2/3", Description: "tabs", Group: KeyGroupView},
	{Keys: "tab", Description: "focus chat/composer/channels", Group: KeyGroupView},
	{Keys: "?", Description: "help", Group: KeyGroupView},
	{Keys: "</>", Description: "resize pane", Group: KeyGroupView},
	{Keys: "=", Description: "reset pane sizes", Group: KeyGroupView},

	{Keys: "ctrl+t", Description: "theme", Group: KeyGroupDisplay},
	{Keys: "ctrl+g", Description: "layout", Group: KeyGroupDisplay},
	{Keys: "ctrl+b", Description: "badges", Group: KeyGroupDisplay},
	{Keys: "ctrl+y", Description: "emote highlight", Group: KeyGroupDisplay},
	{Keys: "ctrl+n", Description: "full names", Group: KeyGroupDisplay},

	{Keys: "ctrl+p", Description: "commands", Group: KeyGroupSession},
	{Keys: "ctrl+r", Description: "reconnect", Group: KeyGroupSession},
	{Keys: "ctrl+l", Description: "clear (asks first)", Group: KeyGroupSession},
	{Keys: "q", Description: "quit", Group: KeyGroupSession},
	{Keys: "ctrl+c", Description: "quit", Group: KeyGroupSession},

	{Keys: "j/k", Description: "move", Context: KeyContextSidebar},
	{Keys: "l/enter", Description: "switch", Context: KeyContextSidebar},
	{Keys: "x/d/delete", Description: "close", Context: KeyContextSidebar},
	{Keys: "h/esc", Description: "back to chat", Context: KeyContextSidebar},

	{Keys: "tab/shift+tab", Description: "field", Context: KeyContextStreamInfo},
	{Keys: "enter", Description: "edit/apply", Context: KeyContextStreamInfo},
	{Keys: "ctrl+s", Description: "save", Context: KeyContextStreamInfo},
	{Keys: "esc", Description: "cancel/clear", Context: KeyContextStreamInfo},

	{Keys: "enter", Description: "choose", Context: KeyContextPicker},
	{Keys: "esc", Description: "cancel", Context: KeyContextPicker},
	{Keys: "tab/shift+tab", Description: "next/prev", Context: KeyContextPicker},
	{Keys: "home/end", Description: "ends", Context: KeyContextPicker},
	{Keys: "pgup/pgdn", Description: "page", Context: KeyContextPicker},

	{Keys: "y", Description: "copy text", Context: KeyContextInspect},
	{Keys: "Y", Description: "copy author", Context: KeyContextInspect},
	{Keys: "u", Description: "copy link", Context: KeyContextInspect},
	{Keys: "j/k", Description: "select", Context: KeyContextInspect},
	{Keys: "K/esc", Description: "close", Context: KeyContextInspect},

	{Keys: "enter", Description: "send", Context: KeyContextComposer},
	{Keys: "esc", Description: "chat", Context: KeyContextComposer},
	{Keys: "home/ctrl+a", Description: "start", Context: KeyContextComposer},
	{Keys: "end/alt+e", Description: "end", Context: KeyContextComposer},
	{Keys: "alt+b/alt+f", Description: "word", Context: KeyContextComposer},
	{Keys: "ctrl+w", Description: "del word", Context: KeyContextComposer},
	{Keys: "delete", Description: "del", Context: KeyContextComposer},
	{Keys: "up/down", Description: "history", Context: KeyContextComposer},
	{Keys: "ctrl+u", Description: "clear", Context: KeyContextComposer},
}

// KeyBindingFor returns the first binding whose Keys is keys, so a surface
// that advertises a key reads its wording from this table.
func KeyBindingFor(keys string) (KeyBinding, bool) {
	for _, binding := range KeyBindings {
		if binding.Keys == keys {
			return binding, true
		}
	}
	return KeyBinding{}, false
}

// keyBindingsIn returns the bindings of one context, in table order.
func keyBindingsIn(context KeyContext) []KeyBinding {
	var out []KeyBinding
	for _, binding := range KeyBindings {
		if binding.Context == context {
			out = append(out, binding)
		}
	}
	return out
}

// keyBindingsInGroup returns the global bindings for one help section.
func keyBindingsInGroup(group KeyGroup) []KeyBinding {
	var out []KeyBinding
	for _, binding := range keyBindingsIn(KeyContextGlobal) {
		if binding.Group == group {
			out = append(out, binding)
		}
	}
	return out
}

// HelpEntry is one help-bar hint: Keys drawn as a keycap, then Label. A
// bar too narrow for every entry leaves out the lowest Priority ones whole.
type HelpEntry struct {
	Keys, Label string
	Priority    int
}

// HelpGroupEntries is one expanded-help row from the table, earlier
// bindings first in priority.
func HelpGroupEntries(group KeyGroup) []HelpEntry {
	return helpEntries(keyBindingsInGroup(group))
}

// ContextHelpEntries is the footer shown while a surface has the keys.
func ContextHelpEntries(context KeyContext) []HelpEntry {
	return helpEntries(keyBindingsIn(context))
}

func helpEntries(bindings []KeyBinding) []HelpEntry {
	entries := make([]HelpEntry, len(bindings))
	for index, binding := range bindings {
		entries[index] = HelpEntry{Keys: binding.Keys, Label: binding.Description, Priority: len(bindings) - index}
	}
	return entries
}

// CompactFooter is the one-line footer, in the order it reads best rather
// than the order the table declares, with a short label per key. Keys is
// the binding's own Keys value, and TestCompactFooterOnlyNamesDocumentedKeys
// fails if one of them stops existing, so the short form cannot outlive the
// key it advertises. q is the one quit key named here; ctrl+c stays in the
// expanded help.
var CompactFooter = []HelpEntry{
	{Keys: "ctrl+p", Label: "palette", Priority: 90},
	{Keys: "i/o", Label: "compose", Priority: 80},
	{Keys: "j/k", Label: "select", Priority: 50},
	{Keys: "r", Label: "reply", Priority: 70},
	{Keys: "space e", Label: "channels", Priority: 60},
	{Keys: "[/]", Label: "switch", Priority: 40},
	{Keys: "1-4", Label: "filters", Priority: 20},
	{Keys: "ctrl+e", Label: "emotes", Priority: 30},
	{Keys: "?", Label: "help", Priority: 100},
	{Keys: "q", Label: "quit", Priority: 95},
}

// SourceBadgePriority ranks the chat source badge among the CompactFooter
// hints. The badge says whether chat is live Twitch, the mock or local
// history, which no hint says, so it ranks above the in-view hints (select,
// switch, emotes, filters) and shows from 100 columns even as "mock source:
// no network". It ranks below the palette, compose, help, quit, reply and
// channels hints, so it never takes the place of one of them.
const SourceBadgePriority = 55
