package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/assets"
)

// emotePickerState mirrors commandPaletteState's shape: a searchable,
// keyboard-navigable overlay list, opened with Ctrl+E for finding and
// inserting an emote without leaving the composer.
type emotePickerState struct {
	// filterList holds the typed query and the highlighted row, shared with
	// the other searchable overlays so they cannot drift apart.
	filterList
}

func (m *shellModel) toggleEmotePicker() {
	if m.overlays.active == overlayEmotes {
		m.closeOverlay(overlayEmotes)
		return
	}
	m.openOverlay(overlayEmotes)
	m.overlays.emotePicker = emotePickerState{}
}

func (m shellModel) handleEmotePickerKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeOverlay(overlayEmotes)
		return m, nil
	case "enter":
		return m.executeEmotePickerSelection()
	}
	list := &m.overlays.emotePicker.filterList
	count := len(m.visibleEmotePickerEntries())
	if handleFilterListKey(msg, list, count).queryChanged {
		count = len(m.visibleEmotePickerEntries())
	}
	list.clamp(count)
	return m, nil
}

// pasteIntoEmotePicker adds pasted text to the emote search.
func pasteIntoEmotePicker(m shellModel, text string) (shellModel, tea.Cmd) {
	m.overlays.emotePicker.insert([]rune(text))
	m.overlays.emotePicker.clamp(len(m.visibleEmotePickerEntries()))
	return m, nil
}

// visibleEmotePickerEntries filters the active channel's resolved emote set
// by substring match on name (case-insensitive), same filtering style as
// the command palette.
func (m shellModel) visibleEmotePickerEntries() []assets.EmoteEntry {
	all := m.activeEmoteEntries()
	query := strings.TrimSpace(strings.ToLower(m.overlays.emotePicker.query))
	if query == "" {
		return all
	}
	filtered := make([]assets.EmoteEntry, 0, len(all))
	for _, entry := range all {
		if strings.Contains(strings.ToLower(entry.Name), query) {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// executeEmotePickerSelection appends the selected emote's name plus a
// trailing space to the composer (matching the composer's append-only text
// model) and closes the picker.
func (m shellModel) executeEmotePickerSelection() (shellModel, tea.Cmd) {
	entries := m.visibleEmotePickerEntries()
	if len(entries) == 0 {
		m.closeOverlay(overlayEmotes)
		return m, nil
	}
	m.overlays.emotePicker.clamp(len(entries))
	m.insertComposerText(entries[m.overlays.emotePicker.selected].Name + " ")
	m.closeOverlay(overlayEmotes)
	return m, nil
}

func (m shellModel) emotePickerView(layout shellLayout) string {
	return m.renderOverlayPane(overlayPaneSpec{
		icon:   "😀",
		title:  "Emote Search",
		accent: m.theme.Error,
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return m.stylePickerLines(m.emotePickerRows(width, height), width)
		},
	})
}

func (m shellModel) emotePickerRows(width, height int) filterListRows {
	header := " Emote search"
	if query := m.overlays.emotePicker.query; query != "" {
		header += ": " + query
	}
	entries := m.visibleEmotePickerEntries()
	labels := make([]string, len(entries))
	for i, entry := range entries {
		labels[i] = entry.Name
	}
	view := filterListView{header: header, labels: labels, selected: m.overlays.emotePicker.selected, empty: filterListEmptyRow}
	return view.rows(width, height)
}
