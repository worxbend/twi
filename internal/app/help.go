package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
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
		styled[i] = widget.RenderRuns(width, tokens.Surface, helpLineRuns(line, tokens)...)
	}
	return strings.Join(styled, "\n")
}

// helpLineRuns styles one help row without changing its text: the "keys"
// half of each "keys: description" part becomes a keycap (raised fill,
// accent, bold), descriptions stay muted, and the " | " group separators
// recede to faint. Parts with no ": " (the compact fallbacks) pass through
// quietly.
func helpLineRuns(line string, tokens theme.Tokens) []widget.Run {
	var runs []widget.Run
	parts := strings.Split(line, " | ")
	for index, part := range parts {
		if index > 0 {
			runs = append(runs, widget.SeparatorRun(" | ", tokens))
		}
		if keys, description, found := strings.Cut(part, ": "); found {
			runs = append(runs, widget.Keycap(keys, tokens))
			runs = append(runs, widget.Run{Text: ": ", Foreground: tokens.Faint})
			runs = append(runs, widget.Run{Text: description, Foreground: tokens.Muted})
		} else if rest, ok := strings.CutPrefix(part, "⌨ "); ok {
			runs = append(runs, widget.Run{Text: "⌨ ", Foreground: tokens.Accent, Bold: true})
			runs = append(runs, widget.Run{Text: rest, Foreground: tokens.Muted})
		} else {
			runs = append(runs, widget.Run{Text: part, Foreground: tokens.Muted})
		}
	}
	return runs
}

func helpLines(m shellModel, width, height int) []string {
	if height <= 0 {
		return nil
	}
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
		if context := keyContextFor(m.overlays.active, m.activeTab, m.focus); context != widget.KeyContextGlobal {
			return []string{widget.ContextHelpLine(context)}
		}
		line := widget.CompactHelpLine()
		if width >= 112 {
			line += " | " + source
		}
		return []string{line}
	}

	var lines []string
	if width < 38 {
		// Below 38 columns fall back to a hand-picked set of core keys.
		lines = []string{
			" ctrl+p: commands",
			" i/esc | tab | jk",
			" ?: help | ctrl+c: quit",
		}
	} else {
		// Wide help is generated from keyBindings; display toggles go last so
		// navigation keys survive truncation on short terminals.
		lines = []string{
			widget.HelpGroupLine(widget.KeyGroupChat),
			widget.HelpGroupLine(widget.KeyGroupChannels),
			widget.HelpGroupLine(widget.KeyGroupView),
			widget.HelpGroupLine(widget.KeyGroupSession) + " | " + source,
			widget.HelpGroupLine(widget.KeyGroupDisplay),
		}
	}
	if len(lines) > height {
		return lines[:height]
	}
	return lines
}
