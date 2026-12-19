package widget

import tea "charm.land/bubbletea/v2"

// FilterList is the "type to narrow, arrow to pick" state that every
// searchable overlay in the shell needs: the command palette, the emote
// picker, the channel picker and the category picker all work this way.
//
// The rows themselves are deliberately not stored here. Each overlay builds
// its own rows on demand (from the command table, from Twitch search results,
// from the follow list), so the methods below take the current row count, or a
// func that counts them, instead of holding the rows.
type FilterList struct {
	// Query is the raw text typed into the overlay's search field.
	Query string
	// Selected is the index of the highlighted row within the rows the
	// overlay is currently showing, which is the already-filtered list.
	Selected int
}

// StepSelection is where a list key moves a highlight at selected in a list
// of count rows that shows page rows at a time. up/down and shift+tab/tab
// step one row and wrap around both ends, so up on the first row lands on the
// last; home and end jump to the ends; pgup and pgdown step a page and stop
// at the ends. With no rows the highlight parks at 0. ok is false for any
// other key. The pickers, the theme page and the Stream Info fields all move
// through it, so the list keys mean the same everywhere.
func StepSelection(key string, selected, count, page int) (next int, ok bool) {
	last := count - 1
	switch key {
	case "up", "shift+tab":
		next = selected - 1
		if next < 0 {
			next = last
		}
	case "down", "tab":
		next = selected + 1
		if next > last {
			next = 0
		}
	case "home":
		next = 0
	case "end":
		next = last
	case "pgup":
		next = selected - max(page, 1)
	case "pgdown":
		next = selected + max(page, 1)
	default:
		return selected, false
	}
	return DrawnSelection(next, count), true
}

// Clamp pulls the highlight back inside the row list after the rows changed
// underneath it - a new query filtered some away, a search returned fewer
// results. Unlike move it does not wrap: an index past the end lands on the
// last row rather than jumping to the first, which is also where the view
// draws it (DrawnSelection).
func (l *FilterList) Clamp(count int) {
	l.Selected = DrawnSelection(l.Selected, count)
}

// Apply is the one selection rule every searchable overlay follows once a key
// or a paste has been handled and the overlay knows its row count. A query
// edit sends the highlight back to the top row, because the row highlighted
// before the edit is unlikely to sit at the same index in the new rows; then
// the highlight is clamped into the count.
func (l *FilterList) Apply(eff FilterListEffect, count int) {
	if eff.QueryChanged {
		l.Selected = 0
	}
	l.Clamp(count)
}

// Insert appends typed characters to the query through the shared line
// editor, so control characters are dropped as in every other input.
func (l *FilterList) Insert(runes []rune) {
	query := LineEditor{Text: l.Query}
	query.Insert(string(runes))
	l.Query = query.String()
}

// DeleteGrapheme removes the last grapheme cluster of the query. A cluster can
// span several runes (a skin-tone emoji, a flag, a ZWJ family, a letter with a
// combining accent), and removing only its last rune would leave a broken
// piece behind.
func (l *FilterList) DeleteGrapheme() {
	if l.Query == "" {
		return
	}
	l.Query = DeleteLastGrapheme(l.Query)
}

// ClearQuery empties the search field (ctrl+u).
func (l *FilterList) ClearQuery() {
	l.Query = ""
}

// Paste appends pasted text to the query and applies the selection rule, as
// typing it would. rows counts the overlay's rows for the current query.
func (l *FilterList) Paste(text string, rows func() int) FilterListEffect {
	before := l.Query
	l.Insert([]rune(text))
	eff := FilterListEffect{Handled: true, QueryChanged: l.Query != before}
	l.Apply(eff, rows())
	return eff
}

// HandleFilterListKey applies the keys that every searchable overlay treats
// identically: the list keys of StepSelection move the highlight, backspace
// and ctrl+u edit the query, and space or any other printable text is
// appended to it. A handled key ends with Apply.
//
// rows counts the overlay's rows for the list's current query. It is read
// before the key, so the highlight is first clamped onto the row the view
// draws (the rows may have changed since the last key) and moves from there,
// and again after a query edit. page is how many entries the overlay shows,
// the step of pgup and pgdown.
//
// The returned effect leaves each overlay's own handler the keys that are
// specific to it (escape, enter) and tells it whether the query text changed,
// which is when it has to start a new search.
func HandleFilterListKey(msg tea.KeyPressMsg, list *FilterList, rows func() int, page int) FilterListEffect {
	count := rows()
	list.Clamp(count)
	before := list.Query
	if next, ok := StepSelection(msg.String(), list.Selected, count, page); ok {
		list.Selected = next
		return FilterListEffect{Handled: true}
	}
	switch msg.String() {
	case "backspace", "ctrl+h":
		list.DeleteGrapheme()
	case "ctrl+u":
		list.ClearQuery()
	case "space":
		list.Insert([]rune{' '})
	default:
		if msg.Text == "" {
			return FilterListEffect{}
		}
		list.Insert([]rune(msg.Text))
	}
	eff := FilterListEffect{Handled: true, QueryChanged: list.Query != before}
	if eff.QueryChanged {
		count = rows()
	}
	list.Apply(eff, count)
	return eff
}

// FilterListEffect is what HandleFilterListKey or Paste did with the input.
type FilterListEffect struct {
	// Handled is true when the key was one of the shared ones.
	Handled bool
	// QueryChanged is true when the key changed the query text. A backspace
	// on an empty query, or text the line editor drops entirely, is handled
	// without changing it.
	QueryChanged bool
}

// DrawnSelection is the entry a list draws highlighted, and so the one enter
// and a click act on: selected, clamped into the count entries (0 when there
// are none). The rows behind these panes can change under the highlight - a
// search returns fewer results, a channel closes - so a selection can outlive
// the entry it pointed at.
func DrawnSelection(selected, count int) int {
	return max(0, min(selected, count-1))
}

// ListWindowStart is the first entry a list height rows tall draws so that
// selected sits as near the middle as the list's ends allow.
func ListWindowStart(selected, total, height int) int {
	if height <= 0 || total <= height {
		return 0
	}
	start := selected - height/2
	if start < 0 {
		return 0
	}
	if start+height > total {
		return total - height
	}
	return start
}
