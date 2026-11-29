package app

import "strings"

// keyBinding is one documented key and what it does.
//
// The help footer, the expanded help overlay, and the command palette were
// three separately maintained lists, and they had already drifted: ctrl+e
// opens the emote picker dozens of times a session and appeared in none of
// them, discoverable only by reading the README. This table is the single
// source the generated surfaces read from, and keymapCoverage_test.go fails
// when a key is handled in Update without appearing here.
type keyBinding struct {
	// Keys is the binding as a user would type it ("ctrl+e", "space c").
	Keys string
	// Description is the sentence used in expanded help and the palette.
	Description string
	// Group orders bindings within the expanded help.
	Group keyGroup
	// Context is the surface the binding works on. Global bindings fill the
	// help; the others fill the footer while their surface has the keys.
	Context keyContext
}

type keyGroup int

// keyContext names a surface with keys of its own.
type keyContext int

const (
	keyContextGlobal keyContext = iota
	keyContextSidebar
	keyContextStreamInfo
	keyContextPicker
)

const (
	keyGroupChat keyGroup = iota
	keyGroupChannels
	keyGroupView
	keyGroupDisplay
	keyGroupSession
)

// keyBindings is the whole documented keymap, in the order help presents it.
var keyBindings = []keyBinding{
	{Keys: "i/o", Description: "compose", Group: keyGroupChat},
	{Keys: "esc", Description: "back to chat", Group: keyGroupChat},
	{Keys: "j/k", Description: "select message", Group: keyGroupChat},
	{Keys: "pgup/pgdn", Description: "scroll", Group: keyGroupChat},
	{Keys: "r", Description: "reply", Group: keyGroupChat},
	{Keys: "K", Description: "inspect", Group: keyGroupChat},
	{Keys: "@+tab", Description: "complete name", Group: keyGroupChat},
	{Keys: "ctrl+e", Description: "emotes", Group: keyGroupChat},

	{Keys: "space e", Description: "channel sidebar", Group: keyGroupChannels},
	{Keys: "space c", Description: "open channel", Group: keyGroupChannels},
	{Keys: "space x", Description: "close channel", Group: keyGroupChannels},
	{Keys: "space a", Description: "activity column", Group: keyGroupChannels},
	{Keys: "space i", Description: "inspect", Group: keyGroupChannels},
	{Keys: "[/]", Description: "switch", Group: keyGroupChannels},

	{Keys: "1-4", Description: "filters", Group: keyGroupView},
	{Keys: "0", Description: "reset filters", Group: keyGroupView},
	{Keys: "alt+1/2/3", Description: "tabs", Group: keyGroupView},
	{Keys: "tab", Description: "focus chat/composer/channels", Group: keyGroupView},
	{Keys: "?", Description: "help", Group: keyGroupView},
	{Keys: "</>", Description: "resize pane", Group: keyGroupView},
	{Keys: "=", Description: "reset pane sizes", Group: keyGroupView},

	{Keys: "ctrl+t", Description: "theme", Group: keyGroupDisplay},
	{Keys: "ctrl+g", Description: "layout", Group: keyGroupDisplay},
	{Keys: "ctrl+b", Description: "badges", Group: keyGroupDisplay},
	{Keys: "ctrl+y", Description: "emote highlight", Group: keyGroupDisplay},
	{Keys: "ctrl+n", Description: "full names", Group: keyGroupDisplay},

	{Keys: "ctrl+p", Description: "commands", Group: keyGroupSession},
	{Keys: "ctrl+r", Description: "reconnect", Group: keyGroupSession},
	{Keys: "ctrl+l", Description: "clear (asks first)", Group: keyGroupSession},
	{Keys: "q", Description: "quit", Group: keyGroupSession},
	{Keys: "ctrl+c", Description: "quit", Group: keyGroupSession},

	{Keys: "j/k", Description: "move", Context: keyContextSidebar},
	{Keys: "l/enter", Description: "switch", Context: keyContextSidebar},
	{Keys: "x/d/delete", Description: "close", Context: keyContextSidebar},
	{Keys: "h/esc", Description: "back to chat", Context: keyContextSidebar},

	{Keys: "tab/shift+tab", Description: "field", Context: keyContextStreamInfo},
	{Keys: "enter", Description: "edit/apply", Context: keyContextStreamInfo},
	{Keys: "ctrl+s", Description: "save", Context: keyContextStreamInfo},
	{Keys: "esc", Description: "cancel/clear", Context: keyContextStreamInfo},

	{Keys: "enter", Description: "choose", Context: keyContextPicker},
	{Keys: "esc", Description: "cancel", Context: keyContextPicker},
	{Keys: "tab/shift+tab", Description: "next/prev", Context: keyContextPicker},
	{Keys: "home/end", Description: "ends", Context: keyContextPicker},
	{Keys: "pgup/pgdn", Description: "page", Context: keyContextPicker},
}

// keyBindingsIn returns the bindings of one context, in table order.
func keyBindingsIn(context keyContext) []keyBinding {
	var out []keyBinding
	for _, binding := range keyBindings {
		if binding.Context == context {
			out = append(out, binding)
		}
	}
	return out
}

// keyBindingsInGroup returns the global bindings for one help section.
func keyBindingsInGroup(group keyGroup) []keyBinding {
	var out []keyBinding
	for _, binding := range keyBindingsIn(keyContextGlobal) {
		if binding.Group == group {
			out = append(out, binding)
		}
	}
	return out
}

// helpGroupLine renders one expanded-help row from the table.
func helpGroupLine(group keyGroup) string {
	return keysHelpLine(keyBindingsInGroup(group))
}

// contextHelpLine renders the footer shown while a surface has the keys.
func contextHelpLine(context keyContext) string {
	return keysHelpLine(keyBindingsIn(context))
}

// keysHelpLine renders bindings as one "keys: description" help row.
func keysHelpLine(bindings []keyBinding) string {
	parts := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		parts = append(parts, binding.Keys+": "+binding.Description)
	}
	return " " + strings.Join(parts, " | ")
}

// keyContextFor is the surface that has the keys: an open overlay with keys
// of its own first, then the Stream Info tab, then a focused sidebar;
// otherwise the chat view.
func keyContextFor(overlay overlayKind, tab shellTab, focus shellFocus) keyContext {
	panel, open := overlayPanelFor(overlay)
	switch {
	case open && panel.keys != keyContextGlobal:
		return panel.keys
	case tab == tabStreamInfo:
		return keyContextStreamInfo
	case focus == focusSidebar:
		return keyContextSidebar
	}
	return keyContextGlobal
}

// compactFooter is the one-line footer, in the order it reads best rather
// than the order the table declares. Each entry names a binding by its Keys
// value, and TestCompactFooterOnlyNamesDocumentedKeys fails if one of them
// stops existing, so the short form cannot outlive the key it advertises.
var compactFooter = []struct {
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

func compactHelpLine() string {
	parts := make([]string, 0, len(compactFooter))
	for _, entry := range compactFooter {
		parts = append(parts, entry.Label)
	}
	return " " + strings.Join(parts, " | ")
}
