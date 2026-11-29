package app

import tea "charm.land/bubbletea/v2"

// filterList is the "type to narrow, arrow to pick" state that every
// searchable overlay in the shell needs: the command palette, the emote
// picker, the channel picker and the category picker all work this way.
//
// The rows themselves are deliberately not stored here. Each overlay builds
// its own rows on demand (from the command table, from Twitch search results,
// from the follow list), so the methods below take the current row count, or a
// func that counts them, instead of holding the rows.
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
// last row rather than jumping to the first, which is also where the view
// draws it (drawnSelection).
func (l *filterList) clamp(count int) {
	l.selected = drawnSelection(l.selected, count)
}

// apply is the one selection rule every searchable overlay follows once a key
// or a paste has been handled and the overlay knows its row count. A query
// edit sends the highlight back to the top row, because the row highlighted
// before the edit is unlikely to sit at the same index in the new rows; then
// the highlight is clamped into the count.
func (l *filterList) apply(eff filterListEffect, count int) {
	if eff.queryChanged {
		l.selected = 0
	}
	l.clamp(count)
}

// insert appends typed characters to the query through the shared line
// editor, so control characters are dropped as in every other input.
func (l *filterList) insert(runes []rune) {
	query := lineEditor{text: l.query}
	query.insert(string(runes))
	l.query = query.String()
}

// deleteGrapheme removes the last grapheme cluster of the query. A cluster can
// span several runes (a skin-tone emoji, a flag, a ZWJ family, a letter with a
// combining accent), and removing only its last rune would leave a broken
// piece behind.
func (l *filterList) deleteGrapheme() {
	if l.query == "" {
		return
	}
	l.query = deleteLastGrapheme(l.query)
}

// clearQuery empties the search field (ctrl+u).
func (l *filterList) clearQuery() {
	l.query = ""
}

// paste appends pasted text to the query and applies the selection rule, as
// typing it would. rows counts the overlay's rows for the current query.
func (l *filterList) paste(text string, rows func() int) filterListEffect {
	before := l.query
	l.insert([]rune(text))
	eff := filterListEffect{handled: true, queryChanged: l.query != before}
	l.apply(eff, rows())
	return eff
}

// handleFilterListKey applies the keys that every searchable overlay treats
// identically: up/down/tab move the highlight, backspace and ctrl+u edit the
// query, and space or any other printable text is appended to it. A handled
// key ends with apply.
//
// rows counts the overlay's rows for the list's current query. It is read
// before the key, so the highlight is first clamped onto the row the view
// draws (the rows may have changed since the last key) and moves from there,
// and again after a query edit.
//
// The returned effect leaves each overlay's own handler the keys that are
// specific to it (escape, enter) and tells it whether the query text changed,
// which is when it has to start a new search.
func handleFilterListKey(msg tea.KeyPressMsg, list *filterList, rows func() int) filterListEffect {
	count := rows()
	list.clamp(count)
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
	eff := filterListEffect{handled: true, queryChanged: list.query != before}
	if eff.queryChanged {
		count = rows()
	}
	list.apply(eff, count)
	return eff
}

// filterListEffect is what handleFilterListKey or paste did with the input.
type filterListEffect struct {
	// handled is true when the key was one of the shared ones.
	handled bool
	// queryChanged is true when the key changed the query text. A backspace
	// on an empty query, or text the line editor drops entirely, is handled
	// without changing it.
	queryChanged bool
}
