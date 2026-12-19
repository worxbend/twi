package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/assets"
)

// emotePickerState mirrors commandPaletteState's shape: a searchable,
// keyboard-navigable overlay list, opened with Ctrl+E for finding and
// inserting an emote without leaving the composer.
type emotePickerState struct {
	// widget.FilterList holds the typed query and the highlighted row,
	// shared with the other searchable overlays so they cannot drift apart.
	widget.FilterList
}

func toggleEmotePicker(m *shellModel) {
	if m.overlays.active == overlayEmotes {
		closeOverlay(m, overlayEmotes)
		return
	}
	openOverlay(m, overlayEmotes)
	m.overlays.emotePicker = emotePickerState{}
}

func handleEmotePickerKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		closeOverlay(m, overlayEmotes)
		return nil
	case "enter":
		return executeEmotePickerSelection(m)
	}
	page := widget.FilterListPage(m.layout().overlay.contentHeight, widget.FilterListHeaderRows(""))
	widget.HandleFilterListKey(msg, &m.overlays.emotePicker.FilterList, func() int { return len(visibleEmotePickerEntries(*m)) }, page)
	return nil
}

// pasteIntoEmotePicker adds pasted text to the emote search.
func pasteIntoEmotePicker(m *shellModel, text string) tea.Cmd {
	m.overlays.emotePicker.Paste(text, func() int { return len(visibleEmotePickerEntries(*m)) })
	return nil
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
func executeEmotePickerSelection(m *shellModel) tea.Cmd {
	entries := visibleEmotePickerEntries(*m)
	if len(entries) == 0 {
		closeOverlay(m, overlayEmotes)
		return nil
	}
	insertComposerText(m, entries[widget.DrawnSelection(m.overlays.emotePicker.Selected, len(entries))].Name+" ")
	closeOverlay(m, overlayEmotes)
	return nil
}

func emotePickerView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, layout, overlayPaneSpec{
		icon:   chrome.PaneIcon(chrome.PaneEmotes),
		title:  "Emote Search",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return widget.StylePickerLines(tokens(m), emotePickerRows(m, width, height), width)
		},
	})
}

// emotePickerRows lists the matching emotes, each badged with the list it
// came from when the emote index knows it. Only the drawn rows are
// formatted: a channel's emote set runs to hundreds.
func emotePickerRows(m shellModel, width, height int) widget.FilterListRows {
	entries := visibleEmotePickerEntries(m)
	n := len(entries)
	view := widget.FilterListView{Query: m.overlays.emotePicker.Query, Placeholder: "search emotes", Count: widget.Count(n, "emote", "emotes"),
		Labels: make([]string, n), Tags: make([]string, n), Selected: m.overlays.emotePicker.Selected, Empty: widget.FilterListEmptyRow}
	start, end := view.LabelWindow(n, height)
	for i := start; i < end; i++ {
		view.Labels[i], view.Tags[i] = entries[i].Name, widget.EmoteSourceTag(entries[i].Source, activeChannelName(m))
	}
	return view.Rows(width, height)
}
