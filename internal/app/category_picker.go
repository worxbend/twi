package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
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
	if m.overlays.categoryPicker.paste(text, func() int { return len(m.categoryPickerEntries()) }).queryChanged {
		return m, m.debounceCategorySearch()
	}
	return m, nil
}

func (m shellModel) handleCategoryPickerKey(msg tea.KeyPressMsg) (shellModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.closeOverlay(overlayCategory)
		return m, nil
	case "enter":
		return m.commitCategoryPickerSelection()
	}
	picker := &m.overlays.categoryPicker
	status := picker.status(m.services.broadcast.Has(broadcast.FeatureCategories))
	page := filterListPage(m.layout().overlay, filterListHeaderRows(status))
	rows := func() int { return len(m.categoryPickerEntries()) }
	if handleFilterListKey(msg, &picker.filterList, rows, page).queryChanged {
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
	selected := entries[drawnSelection(m.overlays.categoryPicker.selected, len(entries))]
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

func (m *shellModel) onCategoryPickerDebounce(msg categoryPickerDebounceMsg) tea.Cmd {
	if msg.generation != m.overlays.categoryPicker.generation {
		return nil
	}
	return m.scheduleCategorySearch()
}

func (m *shellModel) onCategoryPickerResults(msg categoryPickerResultsMsg) {
	if msg.generation != m.overlays.categoryPicker.generation {
		return
	}
	m.overlays.categoryPicker.loading = false
	if msg.err != nil {
		m.overlays.categoryPicker.err = helixUserMessage(msg.err, helixAuthFailedDetail)
		m.overlays.categoryPicker.results = nil
		return
	}
	m.overlays.categoryPicker.err = ""
	m.overlays.categoryPicker.results = msg.results
	m.overlays.categoryPicker.selected = 0
}

func (m shellModel) categoryPickerView(layout shellLayout) string {
	return m.renderOverlayPane(overlayPaneSpec{
		icon:   "🎮",
		title:  "Category Search",
		accent: m.theme.Warning,
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return m.stylePickerLines(m.categoryPickerRows(width, height), width)
		},
	})
}

func (m shellModel) categoryPickerRows(width, height int) filterListRows {
	picker := m.overlays.categoryPicker
	header := " Category search (enter=select, esc=cancel)"
	if picker.query != "" {
		header = " Category search: " + picker.query
	}
	entries := m.categoryPickerEntries()
	labels := make([]string, len(entries))
	for i, entry := range entries {
		labels[i] = entry.Name
	}
	view := filterListView{
		header:   header,
		status:   picker.status(m.services.broadcast.Has(broadcast.FeatureCategories)),
		labels:   labels,
		selected: picker.selected,
	}
	return view.rows(width, height)
}

// status is the note the picker draws under its header, so the typed query
// stays in the header: why there is no search, the search in flight or its
// error, or a hint while nothing is typed. available reports whether the
// session can search Twitch categories at all.
func (s categoryPickerState) status(available bool) string {
	switch {
	case !available:
		return "unavailable (missing Twitch API credentials)"
	case s.loading:
		return "searching..."
	case s.err != "":
		return s.err
	case strings.TrimSpace(s.query) == "":
		return "type to search Twitch categories"
	}
	return ""
}
