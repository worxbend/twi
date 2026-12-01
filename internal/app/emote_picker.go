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

func toggleEmotePicker(m *shellModel) {
	if m.overlays.active == overlayEmotes {
		closeOverlay(m, overlayEmotes)
		return
	}
	openOverlay(m, overlayEmotes)
	m.overlays.emotePicker = emotePickerState{}
}

func handleEmotePickerKey(m shellModel, msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		closeOverlay(&m, overlayEmotes)
		return m, nil
	case "enter":
		return executeEmotePickerSelection(m)
	}
	page := filterListPage(m.layout().overlay.contentHeight, filterListHeaderRows(""))
	handleFilterListKey(msg, &m.overlays.emotePicker.filterList, func() int { return len(visibleEmotePickerEntries(m)) }, page)
	return m, nil
}

// pasteIntoEmotePicker adds pasted text to the emote search.
func pasteIntoEmotePicker(m shellModel, text string) (shellModel, tea.Cmd) {
	m.overlays.emotePicker.Paste(text, func() int { return len(visibleEmotePickerEntries(m)) })
	return m, nil
}

// visibleEmotePickerEntries filters the active channel's resolved emote set
// by substring match on name (case-insensitive), same filtering style as
// the command palette.
func visibleEmotePickerEntries(m shellModel) []assets.EmoteEntry {
	all := activeEmoteEntries(m)
	query := strings.TrimSpace(strings.ToLower(m.overlays.emotePicker.Query))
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
func executeEmotePickerSelection(m shellModel) (shellModel, tea.Cmd) {
	entries := visibleEmotePickerEntries(m)
	if len(entries) == 0 {
		closeOverlay(&m, overlayEmotes)
		return m, nil
	}
	insertComposerText(&m, entries[drawnSelection(m.overlays.emotePicker.Selected, len(entries))].Name+" ")
	closeOverlay(&m, overlayEmotes)
	return m, nil
}

func emotePickerView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, overlayPaneSpec{
		icon:   m.paneIcon(paneEmotes),
		title:  "Emote Search",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return stylePickerLines(tokens(m), emotePickerRows(m, width, height), width)
		},
	})
}

func emotePickerRows(m shellModel, width, height int) filterListRows {
	header := " Emote search"
	if query := m.overlays.emotePicker.Query; query != "" {
		header += ": " + query
	}
	entries := visibleEmotePickerEntries(m)
	labels := make([]string, len(entries))
	for i, entry := range entries {
		labels[i] = entry.Name
	}
	view := filterListView{Header: header, Labels: labels, Selected: m.overlays.emotePicker.Selected, Empty: filterListEmptyRow}
	return view.Rows(width, height)
}
