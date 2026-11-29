package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/termtext"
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
	handleFilterListKey(msg, &m.overlays.emotePicker.filterList, len(m.visibleEmotePickerEntries()))
	m.overlays.emotePicker.clamp(len(m.visibleEmotePickerEntries()))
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
			lines := m.emotePickerLines(width, height)
			selectedLine := pickerSelectedLine(m.overlays.emotePicker.selected, len(m.visibleEmotePickerEntries()), height)
			return m.stylePickerLines(lines, width, selectedLine)
		},
	})
}

func (m shellModel) emotePickerLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	query := m.overlays.emotePicker.query
	header := " Emote search"
	if query != "" {
		header += ": " + query
	}
	lines := []string{termtext.Fit(header, width)}
	if height == 1 {
		return lines
	}

	entries := m.visibleEmotePickerEntries()
	if len(entries) == 0 {
		lines = append(lines, termtext.Fit("  no matches", width))
	} else {
		start, selected := pickerWindow(m.overlays.emotePicker.selected, len(entries), height)
		for i := start; i < len(entries) && len(lines) < height; i++ {
			prefix := "  "
			if i == selected {
				prefix = "> "
			}
			lines = append(lines, termtext.Fit(prefix+entries[i].Name, width))
		}
	}
	for len(lines) < height {
		lines = append(lines, termtext.Fit("", width))
	}
	return lines[:height]
}
