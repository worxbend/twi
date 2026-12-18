package widget

import "github.com/worxbend/twi/internal/termtext"

// FilterListEmptyRow is what a searchable overlay draws under its header
// when its query matches nothing.
const FilterListEmptyRow = "no matches"

// FilterListPrompt opens the query row of every searchable overlay; the
// pane's title already names what is searched.
const FilterListPrompt = " ❯ "

// filterListLabelMinCells is the fewest cells an entry's label keeps
// before the entry gives up its tag, then its keycap, for the room.
const filterListLabelMinCells = 12

// FilterListView is what a searchable overlay draws: a prompt row holding
// the query and a match count, an optional status row, then a window of
// entry labels with the highlighted one marked and each entry's tag and
// keycap flush right. The command palette and the emote, channel and
// category pickers all draw through it, so windowing and the empty state
// live in one place.
type FilterListView struct {
	// Query is the typed text the prompt row shows after FilterListPrompt.
	Query string
	// Placeholder stands in for an empty Query, drawn quiet; "" leaves the
	// prompt bare.
	Placeholder string
	// Count is the note right-aligned on the prompt row ("27 commands");
	// "" draws none, and a row too narrow for it and the query drops it.
	Count string
	// Status is a note drawn under the prompt row (a request in flight, one
	// that failed, a hint), so that row can keep showing the typed query;
	// "" draws no row.
	Status string
	// Labels are the entries' texts in list order, without the selection
	// marker.
	Labels []string
	// Keys are the entries' shortcuts, parallel to Labels, drawn as keycaps
	// flush right so they line up in one column; nil or "" draws none.
	Keys []string
	// Tags are short quiet notes parallel to Labels, drawn before an
	// entry's keycap ("active", "global", "emoji"); nil or "" draws none.
	Tags     []string
	Selected int
	// Empty is the row drawn when Labels is empty; "" draws no row.
	Empty string
}

// FilterListAside is the right-hand column of one entry row as drawn: its
// tag and keycap text, either "" when it was left out for the room.
type FilterListAside struct {
	Tag, Key string
}

// Cells is how many cells the aside takes at the right end of its row: the
// tag, a space, and the keycap with its padding.
func (a FilterListAside) Cells() int {
	cells := termtext.Width(a.Tag)
	if a.Key != "" {
		cells += termtext.Width(a.Key) + 2
		if a.Tag != "" {
			cells++
		}
	}
	return cells
}

// FilterListRows are the rows a FilterListView draws and the ones that are
// styled apart from the rest. Lines are the plain rows, each exactly width
// cells, asides and count included. SelectedRow, StatusRow and EmptyRow
// index Lines, or are -1 when that row is not drawn.
type FilterListRows struct {
	Lines []string
	// Asides holds each line's right-hand column, parallel to Lines; the
	// zero aside is no column.
	Asides []FilterListAside
	// Count is the prompt row's count as drawn, "" when it did not fit.
	Count string
	// Placeholder reports that the prompt row shows the placeholder.
	Placeholder bool
	SelectedRow int
	StatusRow   int
	EmptyRow    int
}

// FilterListHeaderRows is how many rows a FilterListView with this status
// draws above its first entry: the header, plus the status row when there is
// one. A click replays the window with it.
func FilterListHeaderRows(status string) int {
	if status == "" {
		return 1
	}
	return 2
}

// FilterListPage is how many entries fit under headerRows in a strip whose
// content is contentHeight rows. That count is the step of pgup and pgdown.
func FilterListPage(contentHeight, headerRows int) int {
	return max(contentHeight-headerRows, 1)
}

// Rows lays the view out in exactly height rows of width cells: the prompt
// row, the status row, the window of labels around the selection, then
// blank rows.
func (v FilterListView) Rows(width, height int) FilterListRows {
	rows := FilterListRows{SelectedRow: -1, StatusRow: -1, EmptyRow: -1}
	if height <= 0 {
		return rows
	}
	prompt := v.promptLine(&rows, width)
	lines := []string{prompt}
	if v.Status != "" && height > 1 {
		rows.StatusRow = len(lines)
		lines = append(lines, "  "+v.Status)
	}
	// pickerWindow sizes the list as a pane under one header row; the status
	// row, when drawn, takes one more row off that pane.
	listPane := height - len(lines) + 1
	rows.Asides = make([]FilterListAside, height)
	switch {
	case listPane <= 1:
	case len(v.Labels) > 0:
		rows.SelectedRow = len(lines) - 1 + PickerSelectedLine(v.Selected, len(v.Labels), listPane)
		start, end := v.LabelWindow(len(v.Labels), height)
		selected := DrawnSelection(v.Selected, len(v.Labels))
		for i := start; i < end; i++ {
			line, aside := v.entryLine(i, i == selected, width)
			rows.Asides[len(lines)] = aside
			lines = append(lines, line)
		}
	case v.Empty != "":
		rows.EmptyRow = len(lines)
		lines = append(lines, "  "+v.Empty)
	}
	rows.Lines = PadPaneLines(lines, width, height)
	return rows
}

// promptLine is the prompt row: FilterListPrompt, the query or the
// placeholder, and the count flush right when it fits two cells clear of
// them. A query too long for the row is cut with Ellipsis.
func (v FilterListView) promptLine(rows *FilterListRows, width int) string {
	text := v.Query
	if text == "" && v.Placeholder != "" {
		text, rows.Placeholder = v.Placeholder, true
	}
	text = FilterListPrompt + text
	countCells := termtext.Width(v.Count)
	if v.Count == "" || termtext.Width(text)+2+countCells > width {
		return Cut(text, width)
	}
	rows.Count = v.Count
	return termtext.Fit(text, width-countCells) + v.Count
}

// entryLine is entry i's row: the selection marker, the label, and the
// aside flush right. A row short of room cuts the label with Ellipsis down
// to filterListLabelMinCells, then drops the tag, then the keycap.
func (v FilterListView) entryLine(i int, selected bool, width int) (string, FilterListAside) {
	prefix := "  "
	if selected {
		prefix = PickerSelectedPrefix
	}
	label := v.Labels[i]
	aside := FilterListAside{Tag: entryAt(v.Tags, i), Key: entryAt(v.Keys, i)}
	room := width - termtext.Width(prefix)
	need := min(termtext.Width(label), filterListLabelMinCells)
	for aside.Cells() > 0 && room-aside.Cells()-1 < need {
		if aside.Tag != "" {
			aside.Tag = ""
		} else {
			aside.Key = ""
		}
	}
	if aside.Cells() > 0 {
		room -= aside.Cells() + 1
	}
	text := termtext.Fit(prefix+Cut(label, room), width-aside.Cells()) + aside.Tag
	if aside.Tag != "" && aside.Key != "" {
		text += " "
	}
	if aside.Key != "" {
		text += " " + aside.Key + " "
	}
	return text, aside
}

// entryAt is values[i], or "" past the end of values.
func entryAt(values []string, i int) string {
	if i < len(values) {
		return values[i]
	}
	return ""
}

// LabelWindow is the range [start, end) of a list of total labels that Rows
// draws in height rows, given the view's Status and Selected. A caller with
// many entries formats only those labels and leaves the rest "".
func (v FilterListView) LabelWindow(total, height int) (start, end int) {
	headerRows := 1
	if v.Status != "" && height > 1 {
		headerRows = 2
	}
	if total <= 0 || height-headerRows+1 <= 1 {
		return 0, 0
	}
	start, _ = pickerWindow(v.Selected, total, height-headerRows+1)
	return start, min(total, start+height-headerRows)
}

// DrawnSelection is the entry a list draws highlighted, and so the one enter
// and a click act on: selected, clamped into the count entries (0 when there
// are none). The rows behind these panes can change under the highlight - a
// search returns fewer results, a channel closes - so a selection can outlive
// the entry it pointed at.
func DrawnSelection(selected, count int) int {
	return max(0, min(selected, count-1))
}

// pickerWindow decides which slice of a selectable list a pane should draw and
// which entry in it is highlighted.
//
// It returns the index to start drawing from and the selection to highlight,
// with an out-of-range selection clamped (see DrawnSelection). One row of the
// pane goes to the filter line above the list, which is why the window is one
// shorter than the pane.
func pickerWindow(selected, total, paneHeight int) (start, active int) {
	selected = DrawnSelection(selected, total)
	return ListWindowStart(selected, total, paneHeight-1), selected
}

// PickerSelectedLine computes which row index of a picker's drawn lines
// holds the highlight: one header row plus the selection's offset inside the
// window pickerWindow draws, or -1 when no entry row is drawn.
func PickerSelectedLine(selected, total, height int) int {
	if total <= 0 || height <= 1 {
		return -1
	}
	start, active := pickerWindow(selected, total, height)
	return 1 + active - start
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
