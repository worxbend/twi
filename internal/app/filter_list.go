package app

import tea "charm.land/bubbletea/v2"

// filterList is the "type to narrow, arrow to pick" state that every
// searchable overlay in the shell needs: the command palette, the emote
// picker, the channel picker and the category picker all work this way.
//
// The rows themselves are deliberately not stored here. Each overlay builds
// its own rows on demand (from the command table, from Twitch search results,
// from the follow list), so the methods below take the current row count as an
// argument instead of holding the rows.
type filterList struct {
	// query is the raw text typed into the overlay's search field.
	query string
	// selected is the index of the highlighted row within the rows the
	// overlay is currently showing, which is the already-filtered list.
	selected int
}

// move steps the highlight by delta rows, wrapping around both ends: pressing
// up on the first row lands on the last one and down on the last row lands
// back on the first. count is how many rows the overlay is showing right now;
// when there are none the highlight is parked at 0.
func (l *filterList) move(delta, count int) {
	if count <= 0 {
		l.selected = 0
		return
	}
	l.selected += delta
	if l.selected < 0 {
		l.selected = count - 1
	}
	if l.selected >= count {
		l.selected = 0
	}
}

// clamp pulls the highlight back inside the row list after the rows changed
// underneath it - a new query filtered some away, a search returned fewer
// results. Unlike move it does not wrap: an index past the end lands on the
// last row rather than jumping to the first.
func (l *filterList) clamp(count int) {
	if count <= 0 {
		l.selected = 0
		return
	}
	if l.selected < 0 {
		l.selected = 0
	}
	if l.selected >= count {
		l.selected = count - 1
	}
}

// insert appends typed characters to the query through the shared line
// editor, so control characters are dropped as in every other input, and
// sends the highlight back to the top row. The highlight is reset because the
// row that was highlighted before the edit is unlikely to still sit at the
// same index once the narrower query is applied.
func (l *filterList) insert(runes []rune) {
	query := lineEditor{text: l.query}
	query.insert(string(runes))
	l.query = query.String()
	l.selected = 0
}

// deleteGrapheme removes the last grapheme cluster of the query and, like
// insert, sends the highlight back to the top row. A cluster can span several
// runes (a skin-tone emoji, a flag, a ZWJ family, a letter with a combining
// accent), and removing only its last rune would leave a broken piece behind.
func (l *filterList) deleteGrapheme() {
	if l.query == "" {
		return
	}
	l.query = deleteLastGrapheme(l.query)
	l.selected = 0
}

// clearQuery empties the search field (ctrl+u) and sends the highlight back to
// the top row.
func (l *filterList) clearQuery() {
	l.query = ""
	l.selected = 0
}

// handleFilterListKey applies the keys that every searchable overlay treats
// identically: up/down/tab move the highlight, backspace and ctrl+u edit the
// query, and space or any other printable text is appended to it.
//
// count is how many rows the overlay is showing, which the highlight needs in
// order to wrap around the ends of the list.
//
// The returned effect leaves each overlay's own handler the keys that are
// specific to it (escape, enter) and tells it whether the query text changed,
// which is when it has to re-filter its rows or start a new search.
func handleFilterListKey(msg tea.KeyPressMsg, list *filterList, count int) filterListEffect {
	before := list.query
	switch msg.String() {
	case "up":
		list.move(-1, count)
	case "down", "tab":
		list.move(1, count)
	case "backspace", "ctrl+h":
		list.deleteGrapheme()
	case "ctrl+u":
		list.clearQuery()
	case "space":
		list.insert([]rune{' '})
	default:
		if msg.Text == "" {
			return filterListEffect{}
		}
		list.insert([]rune(msg.Text))
	}
	return filterListEffect{handled: true, queryChanged: list.query != before}
}

// filterListEffect is what handleFilterListKey did with a key.
type filterListEffect struct {
	// handled is true when the key was one of the shared ones.
	handled bool
	// queryChanged is true when the key changed the query text. A backspace
	// on an empty query, or text the line editor drops entirely, is handled
	// without changing it.
	queryChanged bool
}
