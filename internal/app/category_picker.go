package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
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
	// widget.FilterList holds the typed query and the highlighted row,
	// shared with the other searchable overlays so they cannot drift apart.
	widget.FilterList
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
func openCategoryPicker(m *shellModel) tea.Cmd {
	openOverlay(m, overlayCategory)
	query := strings.TrimSpace(m.streamInfo.values[streamInfoFieldCategory])
	// The generation carries over (bumped) rather than resetting to zero: a
	// search still in flight from a previous open must stay stale.
	m.overlays.categoryPicker = categoryPickerState{
		Query:      query,
		generation: m.overlays.categoryPicker.generation + 1,
	}
	return scheduleCategorySearch(m)
}

// resetCategoryPicker closes the picker's state. Bumping the generation
// discards a debounce tick or search response from the closing session when
// it lands, instead of letting it mutate a reopened picker.
func resetCategoryPicker(m *shellModel) {
	m.overlays.categoryPicker = categoryPickerState{generation: m.overlays.categoryPicker.generation + 1}
}

// pasteIntoCategoryPicker adds pasted text to the query and debounces the
// search, as typing does.
func pasteIntoCategoryPicker(m *shellModel, text string) tea.Cmd {
	if m.overlays.categoryPicker.Paste(text, func() int { return len(categoryPickerEntries(*m)) }).QueryChanged {
		return debounceCategorySearch(m)
	}
	return nil
}

func handleCategoryPickerKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		closeOverlay(m, overlayCategory)
		return nil
	case "enter":
		return commitCategoryPickerSelection(m)
	}
	picker := &m.overlays.categoryPicker
	status := picker.status(m.services.broadcast)
	page := chrome.FilterListPage(m.layout().overlay.contentHeight, chrome.FilterListHeaderRows(status))
	rows := func() int { return len(categoryPickerEntries(*m)) }
	if widget.HandleFilterListKey(msg, &picker.FilterList, rows, page).QueryChanged {
		return debounceCategorySearch(m)
	}
	return nil
}

// commitCategoryPickerSelection applies the highlighted entry to the Stream
// Info Category field (both display name and Twitch game ID, so saving never
// needs a separate name->ID resolution step) and closes the picker. The
// pinned first entry clears the category entirely.
func commitCategoryPickerSelection(m *shellModel) tea.Cmd {
	entries := categoryPickerEntries(*m)
	selected := entries[widget.DrawnSelection(m.overlays.categoryPicker.Selected, len(entries))]
	m.streamInfo.setCategory(selected)
	closeOverlay(m, overlayCategory)
	return nil
}

// categoryPickerEntries pins a synthetic "no category" entry first (Twitch
// has no search result for "clear the category", so the picker offers it
// directly) followed by the current search results ranked against the query.
func categoryPickerEntries(m shellModel) []broadcast.Game {
	results := m.overlays.categoryPicker.results
	if q := widget.NewMatchQuery(m.overlays.categoryPicker.Query); !q.Empty() && len(results) > 1 {
		results = widget.RankStableBy(results, func(game broadcast.Game) widget.MatchTier {
			return q.Match(game.Name)
		})
	}
	entries := make([]broadcast.Game, 0, len(results)+1)
	entries = append(entries, broadcast.Game{Name: "(no category)"})
	entries = append(entries, results...)
	return entries
}

// debounceCategorySearch bumps the request generation and schedules a
// delayed tick carrying it; handleCategoryPickerKey calls this on every
// query-changing key so a burst of keystrokes collapses into one search
// instead of one per keystroke.
func debounceCategorySearch(m *shellModel) tea.Cmd {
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
func scheduleCategorySearch(m *shellModel) tea.Cmd {
	query := strings.TrimSpace(m.overlays.categoryPicker.Query)
	generation := m.overlays.categoryPicker.generation
	if !m.services.broadcast.Has(broadcast.FeatureCategories) || query == "" {
		m.overlays.categoryPicker.loading = false
		m.overlays.categoryPicker.err = ""
		m.overlays.categoryPicker.results = nil
		return nil
	}
	m.overlays.categoryPicker.loading = true
	m.overlays.categoryPicker.err = ""
	return helixCommand(lifetimeContext(*m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		results, err := session.SearchCategories(ctx, query, categoryPickerResultLimit)
		return categoryPickerResultsMsg{generation: generation, results: results, err: err}
	})
}

func onCategoryPickerDebounce(m *shellModel, msg categoryPickerDebounceMsg) tea.Cmd {
	if msg.generation != m.overlays.categoryPicker.generation {
		return nil
	}
	return scheduleCategorySearch(m)
}

func onCategoryPickerResults(m *shellModel, msg categoryPickerResultsMsg) {
	if msg.generation != m.overlays.categoryPicker.generation {
		return
	}
	m.overlays.categoryPicker.loading = false
	if msg.err != nil {
		m.overlays.categoryPicker.err = widget.HelixUserMessage(msg.err, widget.HelixAuthFailedDetail)
		m.overlays.categoryPicker.results = nil
		return
	}
	m.overlays.categoryPicker.err = ""
	m.overlays.categoryPicker.results = msg.results
	m.overlays.categoryPicker.Selected = 0
}

func categoryPickerView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, layout, overlayPaneSpec{
		icon:   chrome.PaneIcon(chrome.PaneCategory),
		title:  "Category Search",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return chrome.StylePickerLines(tokens(m), categoryPickerRows(m, width, height), width)
		},
	})
}

func categoryPickerRows(m shellModel, width, height int) chrome.FilterListRows {
	picker := m.overlays.categoryPicker
	entries := categoryPickerEntries(m)
	labels := make([]string, len(entries))
	for i, entry := range entries {
		labels[i] = entry.Name
	}
	view := chrome.FilterListView{
		Query:    picker.Query,
		Count:    picker.count(),
		Status:   picker.status(m.services.broadcast),
		Labels:   labels,
		Selected: picker.Selected,
	}
	return view.Rows(width, height)
}

// count is the number of results the prompt row shows once something is
// typed; before that there is no search to count.
func (s categoryPickerState) count() string {
	if strings.TrimSpace(s.Query) == "" {
		return ""
	}
	return widget.Count(len(s.results), "category", "categories")
}

// status is the note the picker draws under its header, so the typed query
// stays in the header: why there is no search, the search in flight or its
// error, or a hint while nothing is typed. session tells whether Twitch
// categories can be searched at all.
func (s categoryPickerState) status(session *broadcast.Session) string {
	switch {
	case !session.Has(broadcast.FeatureCategories):
		return "unavailable (missing Twitch API credentials)"
	case s.loading:
		return "searching..."
	case s.err != "":
		return s.err
	case strings.TrimSpace(s.Query) == "":
		return "type to search Twitch categories"
	}
	return ""
}
