package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/theme"
)

func (m shellModel) helpView(width, height int) string {
	lines := m.helpLines(width, height)
	if len(lines) > 0 && width >= 6 {
		lines[0] = "⌨ " + strings.TrimLeft(lines[0], " ")
	}
	tokens := m.tokens()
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
			runs = append(runs, run{text: ": ", foreground: tokens.Faint})
			runs = append(runs, run{text: description, foreground: tokens.Muted})
		case strings.HasPrefix(part, "⌨ "):
			runs = append(runs, run{text: "⌨ ", foreground: tokens.Accent, bold: true})
			runs = append(runs, run{text: strings.TrimPrefix(part, "⌨ "), foreground: tokens.Muted})
		default:
			runs = append(runs, run{text: part, foreground: tokens.Muted})
		}
	}
	return runs
}

func fitLine(value string, width int) string {
	if width <= 0 {
		return ""
	}

	var builder strings.Builder
	used := 0
	graphemes := uniseg.NewGraphemes(value)
	for graphemes.Next() {
		cluster := graphemes.Str()
		clusterWidth := uniseg.StringWidth(cluster)
		if used+clusterWidth > width {
			break
		}
		builder.WriteString(cluster)
		used += clusterWidth
	}
	if used < width {
		builder.WriteString(strings.Repeat(" ", width-used))
	}
	return builder.String()
}

func messageFilterForShortcutRune(r rune) (messageFilter, bool) {
	for _, def := range messageFilterDefinitions {
		if def.shortcut == string(r) {
			return def.filter, true
		}
	}
	return 0, false
}

func (m *shellModel) toggleActiveMessageFilter(filter messageFilter) tea.Cmd {
	m.activeChannelState().messageFilters.toggle(filter)
	m.clampScroll()
	return m.asyncAssetCommand()
}

func (m *shellModel) resetActiveMessageFilters() tea.Cmd {
	state := m.activeChannelState()
	if !state.messageFilters.active() {
		return nil
	}
	state.messageFilters.reset()
	m.clampScroll()
	return m.asyncAssetCommand()
}

func (m *shellModel) scrollBy(delta int) {
	if delta == 0 {
		return
	}
	m.activeChannelState().scrollOffset += delta
	m.clampScroll()
}

func (m *shellModel) clampScroll() {
	active := m.activeChannelState()
	if active.scrollOffset <= 0 {
		// maxScrollOffset is never negative, so the live tail needs no
		// backlog row count: skipping it keeps per-message cost flat.
		active.scrollOffset = 0
		return
	}
	active.scrollOffset = min(active.scrollOffset, m.maxScrollOffset())
}

func (m shellModel) maxScrollOffset() int {
	layout := m.layout()
	visible := layout.chatContentHeight
	total := m.chatRowCount(layout)
	if visible <= 0 || total <= visible {
		return 0
	}
	return total - visible
}

// insertComposerText appends typed or pasted text to the composer.
//
// A bracketed paste arrives as one burst of runes and can carry line breaks
// and more text than Twitch will accept. The transport already refuses to put
// a line break on the wire, but silently sending only part of what the
// composer shows is its own surprise, so both are resolved here where the
// user can still see and edit the result: breaks collapse to spaces, and the
// text stops at Twitch's limit rather than being trimmed later.
func (m *shellModel) insertComposerText(text string) {
	state := m.activeChannelState()
	if state.appendDraft(text) {
		state.sendFeedback = draftCappedFeedback
	}
}

func (m shellModel) helpLines(width, height int) []string {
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

// visibleRows returns the height-row window of rows ending scrollOffset rows
// above the bottom. The window math is chatWindowStart's, shared so the
// renderer and the mouse hit-tester cannot drift apart.
func visibleRows(rows []string, height, scrollOffset int) []string {
	if height <= 0 || len(rows) == 0 {
		return nil
	}
	if len(rows) <= height {
		return rows
	}

	start := chatWindowStart(len(rows), height, scrollOffset)
	return rows[start : start+height]
}

func fitBlock(value string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(value, "\n")
	out := padPaneLines(lines, width, height)
	return strings.Join(out, "\n")
}
