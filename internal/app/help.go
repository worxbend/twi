package app

import (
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
	return widget.RenderHelpBar(helpLines(m, width, height), width, tokens(m))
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
		// Wide help is generated from widget.KeyBindings; display toggles go last so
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
