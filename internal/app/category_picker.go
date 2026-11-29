package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/termtext"
)

const (
	categoryPickerDebounce    = 250 * time.Millisecond
	categoryPickerResultLimit = 20
)

// categoryPickerState drives the Stream Info tab's category search overlay:
// the user types a query, results come from Twitch Helix Search Categories
// (debounced so fast typing doesn't fire one request per keystroke), and
// selecting an entry commits both its display name and its Twitch game ID -
// there is no free-text category value, only a real Twitch category.
type categoryPickerState struct {
	// filterList holds the typed query and the highlighted row, shared with
	// the other searchable overlays so they cannot drift apart.
	filterList
	results    []broadcast.Game
	loading    bool
	err        string
	generation int
}

type categoryPickerDebounceMsg struct{ generation int }

type categoryPickerResultsMsg struct {
	generation int
	results    []broadcast.Game
	err        error
}

// openCategoryPicker opens the overlay seeded with the currently selected
// category (if any) so the first results are immediately relevant, and
// kicks off that initial search without debouncing (unlike per-keystroke
// typing, opening the picker is one deliberate action).
func (m *shellModel) openCategoryPicker() tea.Cmd {
	m.openOverlay(overlayCategory)
	query := strings.TrimSpace(m.streamInfo.category)
	// The generation carries over (bumped) rather than resetting to zero: a
	// search still in flight from a previous open must stay stale.
	m.overlays.categoryPicker = categoryPickerState{
		filterList: filterList{query: query},
		generation: m.overlays.categoryPicker.generation + 1,
	}
	return m.scheduleCategorySearch()
}

// resetCategoryPicker closes the picker's state. Bumping the generation
// discards a debounce tick or search response from the closing session when
// it lands, instead of letting it mutate a reopened picker.
func resetCategoryPicker(m *shellModel) {
	m.overlays.categoryPicker = categoryPickerState{generation: m.overlays.categoryPicker.generation + 1}
}

// pasteIntoCategoryPicker adds pasted text to the query and debounces the
// search, as typing does.
func pasteIntoCategoryPicker(m shellModel, text string) (shellModel, tea.Cmd) {
	m.overlays.categoryPicker.insert([]rune(text))
	return m, m.debounceCategorySearch()
}

func (m shellModel) handleCategoryPickerKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeOverlay(overlayCategory)
		return m, nil
	case "enter":
		return m.commitCategoryPickerSelection()
	case "up":
		m.overlays.categoryPicker.move(-1, len(m.categoryPickerEntries()))
		return m, nil
	case "down", "tab":
		m.overlays.categoryPicker.move(1, len(m.categoryPickerEntries()))
		return m, nil
	case "backspace", "ctrl+h":
		m.overlays.categoryPicker.deleteGrapheme()
		return m, m.debounceCategorySearch()
	case "ctrl+u":
		m.overlays.categoryPicker.clearQuery()
		return m, m.debounceCategorySearch()
	case "space":
		m.overlays.categoryPicker.insert([]rune{' '})
		return m, m.debounceCategorySearch()
	default:
		if msg.Text == "" {
			break
		}
		m.overlays.categoryPicker.insert([]rune(msg.Text))
		return m, m.debounceCategorySearch()
	}
	return m, nil
}

// commitCategoryPickerSelection applies the highlighted entry to the Stream
// Info Category field (both display name and Twitch game ID, so saving never
// needs a separate name->ID resolution step) and closes the picker. The
// pinned first entry clears the category entirely.
func (m shellModel) commitCategoryPickerSelection() (shellModel, tea.Cmd) {
	entries := m.categoryPickerEntries()
	index := m.overlays.categoryPicker.selected
	if index < 0 || index >= len(entries) {
		index = 0
	}
	selected := entries[index]
	m.streamInfo.categoryGameID = selected.ID
	if selected.ID == "" {
		m.streamInfo.category = ""
	} else {
		m.streamInfo.category = selected.Name
	}
	m.closeOverlay(overlayCategory)
	return m, nil
}

// categoryPickerEntries pins a synthetic "no category" entry first (Twitch
// has no search result for "clear the category", so the picker offers it
// directly) followed by the current search results.
func (m shellModel) categoryPickerEntries() []broadcast.Game {
	entries := make([]broadcast.Game, 0, len(m.overlays.categoryPicker.results)+1)
	entries = append(entries, broadcast.Game{Name: "(no category)"})
	entries = append(entries, m.overlays.categoryPicker.results...)
	return entries
}

// debounceCategorySearch bumps the request generation and schedules a
// delayed tick carrying it; handleCategoryPickerKey calls this on every
// query-changing key so a burst of keystrokes collapses into one search
// instead of one per keystroke.
func (m *shellModel) debounceCategorySearch() tea.Cmd {
	m.overlays.categoryPicker.generation++
	generation := m.overlays.categoryPicker.generation
	return tea.Tick(categoryPickerDebounce, func(time.Time) tea.Msg {
		return categoryPickerDebounceMsg{generation: generation}
	})
}

// scheduleCategorySearch issues the actual Helix Search Categories request
// for the current query. Both the debounce tick and the picker's initial
// open call this; the generation captured here is compared against the
// model's current generation when the response (or a superseding debounce
// tick) arrives, so stale results from an old query are discarded.
func (m *shellModel) scheduleCategorySearch() tea.Cmd {
	query := strings.TrimSpace(m.overlays.categoryPicker.query)
	generation := m.overlays.categoryPicker.generation
	if !m.services.broadcast.Has(broadcast.FeatureCategories) || query == "" {
		m.overlays.categoryPicker.loading = false
		m.overlays.categoryPicker.err = ""
		m.overlays.categoryPicker.results = nil
		return nil
	}
	m.overlays.categoryPicker.loading = true
	m.overlays.categoryPicker.err = ""
	return helixCommand(m.lifetimeContext(), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		results, err := session.SearchCategories(ctx, query, categoryPickerResultLimit)
		return categoryPickerResultsMsg{generation: generation, results: results, err: err}
	})
}

func (m shellModel) applyCategoryPickerDebounce(msg categoryPickerDebounceMsg) (shellModel, tea.Cmd) {
	if msg.generation != m.overlays.categoryPicker.generation {
		return m, nil
	}
	return m, m.scheduleCategorySearch()
}

func (m shellModel) applyCategoryPickerResults(msg categoryPickerResultsMsg) shellModel {
	if msg.generation != m.overlays.categoryPicker.generation {
		return m
	}
	m.overlays.categoryPicker.loading = false
	if msg.err != nil {
		m.overlays.categoryPicker.err = helixUserMessage(msg.err, helixAuthFailedDetail)
		m.overlays.categoryPicker.results = nil
		return m
	}
	m.overlays.categoryPicker.err = ""
	m.overlays.categoryPicker.results = msg.results
	m.overlays.categoryPicker.selected = 0
	return m
}

func (m shellModel) categoryPickerView(layout shellLayout) string {
	return m.renderOverlayPane(overlayPaneSpec{
		icon:   "🎮",
		title:  "Category Search",
		accent: m.theme.Warning,
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			lines := m.categoryPickerLines(width, height)
			selectedLine := pickerSelectedLine(m.overlays.categoryPicker.selected, len(m.categoryPickerEntries()), height)
			return m.stylePickerLines(lines, width, selectedLine)
		},
	})
}

func (m shellModel) categoryPickerLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	header := " Category search (enter=select, esc=cancel)"
	switch {
	case !m.services.broadcast.Has(broadcast.FeatureCategories):
		header = " Category search: unavailable (missing Twitch API credentials)"
	case m.overlays.categoryPicker.loading:
		header = " Category search: searching..."
	case m.overlays.categoryPicker.err != "":
		header = " Category search: " + m.overlays.categoryPicker.err
	case m.overlays.categoryPicker.query != "":
		header = " Category search: " + m.overlays.categoryPicker.query
	}
	lines := []string{termtext.Fit(header, width)}
	if height == 1 {
		return lines
	}

	entries := m.categoryPickerEntries()
	start, selected := pickerWindow(m.overlays.categoryPicker.selected, len(entries), height)
	for i := start; i < len(entries) && len(lines) < height; i++ {
		prefix := "  "
		if i == selected {
			prefix = "> "
		}
		lines = append(lines, termtext.Fit(prefix+entries[i].Name, width))
	}
	for len(lines) < height {
		lines = append(lines, termtext.Fit("", width))
	}
	return lines[:height]
}
