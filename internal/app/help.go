package app

import (
	"strings"

	"github.com/worxbend/twi/internal/theme"
)

// helpKey is every input helpView renders. A matching memo is the same text.
type helpKey struct {
	width, height int
	expanded      bool
	source        string
	overlay       overlayKind
	tab           shellTab
	focus         shellFocus
	tokens        theme.Tokens
}

type helpMemo struct {
	key  helpKey
	text string
	ok   bool
}

func helpView(m shellModel, width, height int) string {
	if m.channels == nil {
		return renderHelp(m, width, height)
	}
	key := helpKey{
		width: width, height: height,
		expanded: m.helpExpanded,
		source:   m.sourceDetail,
		overlay:  m.overlays.active,
		tab:      m.activeTab,
		focus:    m.focus,
		tokens:   tokens(m),
	}
	if m.channels.help.ok && m.channels.help.key == key {
		return m.channels.help.text
	}
	text := renderHelp(m, width, height)
	m.channels.help = helpMemo{key: key, text: text, ok: true}
	return text
}

func renderHelp(m shellModel, width, height int) string {
	lines := helpLines(m, width, height)
	if len(lines) > 0 && width >= 6 {
		lines[0] = "⌨ " + strings.TrimLeft(lines[0], " ")
	}
	tokens := tokens(m)
	styled := make([]string, len(lines))
	for i, line := range lines {
		styled[i] = renderRuns(width, tokens.Surface, helpLineRuns(line, tokens)...)
	}
	return strings.Join(styled, "\n")
}

// helpLineRuns styles one help row without changing its text: the "keys"
// half of each "keys: description" part becomes a keycap (raised fill,
// accent, bold), descriptions stay muted, and the " | " group separators
// recede to faint. Parts with no ": " (the compact fallbacks) pass through
// quietly.
func helpLineRuns(line string, tokens theme.Tokens) []run {
	var runs []run
	parts := strings.Split(line, " | ")
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, separatorRun(" | ", tokens))
		}
		keys, description, found := strings.Cut(part, ": ")
		switch {
		case found:
			runs = append(runs, keycap(keys, tokens))
			runs = append(runs, run{Text: ": ", Foreground: tokens.Faint})
			runs = append(runs, run{Text: description, Foreground: tokens.Muted})
		case strings.HasPrefix(part, "⌨ "):
			runs = append(runs, run{Text: "⌨ ", Foreground: tokens.Accent, Bold: true})
			runs = append(runs, run{Text: strings.TrimPrefix(part, "⌨ "), Foreground: tokens.Muted})
		default:
			runs = append(runs, run{Text: part, Foreground: tokens.Muted})
		}
	}
	return runs
}

func helpLines(m shellModel, width, height int) []string {
	source := m.sourceDetail
	if source == "" {
		source = "chat source"
	}
	if !m.helpExpanded {
		if width < 20 {
			return []string{" ^p | tab"}
		}
		if width < 38 {
			return []string{" ctrl+p palette | tab focus"}
		}
		// A surface with keys of its own names them while it has the keys;
		// they appear on no other help surface.
		if context := keyContextFor(m.overlays.active, m.activeTab, m.focus); context != keyContextGlobal {
			return []string{contextHelpLine(context)}
		}
		line := compactHelpLine()
		if width >= 112 {
			line += " | " + source
		}
		return []string{line}
	}

	// Below 38 columns there is no room for the generated groups, so the help
	// falls back to a hand-picked set of the five keys that matter most on a
	// very narrow terminal. This is a deliberate editorial choice rather than
	// a projection of the keymap, which is why it is written out; checking the
	// width first keeps it from looking like the generated lines are being
	// discarded.
	if width < 38 {
		return []string{
			" ctrl+p: commands",
			" i/esc | tab | jk",
			" ?: help | ctrl+c: quit",
		}
	}

	// The wide help is generated from keyBindings so it cannot drift from the
	// keymap. The three surfaces that document keys used to be three
	// hand-maintained lists, and ctrl+e had already fallen out of all of them.
	lines := []string{
		helpGroupLine(keyGroupChat),
		helpGroupLine(keyGroupChannels),
		helpGroupLine(keyGroupView),
		helpGroupLine(keyGroupSession) + " | " + source,
		// Display toggles go last: when a short terminal truncates the help,
		// the navigation keys are the ones that must survive.
		helpGroupLine(keyGroupDisplay),
	}
	if len(lines) > height {
		return lines[:height]
	}
	return lines
}
