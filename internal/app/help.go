package app

import (
	"github.com/worxbend/twi/internal/app/chrome"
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
	if m.helpBar == nil {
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
	if m.helpBar.ok && m.helpBar.key == key {
		return m.helpBar.text
	}
	text := renderHelp(m, width, height)
	*m.helpBar = helpMemo{key: key, text: text, ok: true}
	return text
}

func renderHelp(m shellModel, width, height int) string {
	return chrome.RenderHelpBar(helpRows(m, height), width, tokens(m))
}

// helpRows is what the help bar shows: the compact footer with the chat
// source, the keys of a surface while it has them (they appear on no other
// help surface), or the expanded help, one row per group. Display toggles go
// last so navigation keys survive on short terminals.
func helpRows(m shellModel, height int) []chrome.HelpRow {
	if height <= 0 {
		return nil
	}
	source := m.sourceDetail
	if source == "" {
		source = "chat source"
	}
	if !m.helpExpanded {
		if context := keyContextFor(m.overlays.active, m.activeTab, m.focus); context != widget.KeyContextGlobal {
			return []chrome.HelpRow{{Entries: widget.ContextHelpEntries(context)}}
		}
		return []chrome.HelpRow{{Entries: widget.CompactFooter, Badge: source, BadgePriority: widget.SourceBadgePriority}}
	}
	groups := []widget.KeyGroup{widget.KeyGroupChat, widget.KeyGroupChannels, widget.KeyGroupView, widget.KeyGroupSession, widget.KeyGroupDisplay}
	rows := make([]chrome.HelpRow, len(groups))
	for index, group := range groups {
		rows[index].Entries = widget.HelpGroupEntries(group)
		if group == widget.KeyGroupSession {
			rows[index].Badge = source
		}
	}
	return rows[:min(len(rows), height)]
}
