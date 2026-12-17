package widget

import "strings"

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

// HelpGroupLine renders one expanded-help row from the table.
func HelpGroupLine(group KeyGroup) string {
	return keysHelpLine(keyBindingsInGroup(group))
}

// ContextHelpLine renders the footer shown while a surface has the keys.
func ContextHelpLine(context KeyContext) string {
	return keysHelpLine(keyBindingsIn(context))
}

// keysHelpLine renders bindings as one "keys: description" help row.
func keysHelpLine(bindings []KeyBinding) string {
	parts := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		parts = append(parts, binding.Keys+": "+binding.Description)
	}
	return " " + strings.Join(parts, " | ")
}

// CompactFooter is the one-line footer, in the order it reads best rather
// than the order the table declares. Each entry names a binding by its Keys
// value, and TestCompactFooterOnlyNamesDocumentedKeys fails if one of them
// stops existing, so the short form cannot outlive the key it advertises.
var CompactFooter = []struct {
	Keys  string
	Label string
}{
	{Keys: "ctrl+p", Label: "ctrl+p"},
	{Keys: "i/o", Label: "i/esc"},
	{Keys: "j/k", Label: "jk"},
	{Keys: "space e", Label: "space e/c"},
	{Keys: "[/]", Label: "[]"},
	{Keys: "1-4", Label: "1-4/0"},
	{Keys: "?", Label: "?"},
	{Keys: "r", Label: "r/K"},
	{Keys: "ctrl+e", Label: "ctrl+e"},
	{Keys: "q", Label: "q quit/ctrl+c quit"},
}

func CompactHelpLine() string {
	parts := make([]string, 0, len(CompactFooter))
	for _, entry := range CompactFooter {
		parts = append(parts, entry.Label)
	}
	return " " + strings.Join(parts, " | ")
}
