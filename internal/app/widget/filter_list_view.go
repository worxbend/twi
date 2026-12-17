package widget

// FilterListEmptyRow is what a searchable overlay draws under its header
// when its query matches nothing.
const FilterListEmptyRow = "no matches"

// QueryHeader is the header row of a searchable overlay: " <prompt>: <query>",
// including when query is empty. A request in flight, a failure or a hint is
// a status row under it, so that note never replaces the typed text.
func QueryHeader(prompt, query string) string {
	return " " + prompt + ": " + query
}

// FilterListView is what a searchable overlay draws: a header row holding
// the prompt and query, an optional status row, then a window of entry labels
// with the highlighted one marked. The command palette and the emote, channel
// and category pickers all draw through it, so windowing and the empty state
// live in one place.
type FilterListView struct {
	Header string
	// Status is a note drawn under the header (a request in flight, one
	// that failed, a hint), so the header can keep showing the typed query;
	// "" draws no row.
	Status string
	// Labels are the entries' texts in list order, without the selection
	// marker.
	Labels   []string
	Selected int
	// Empty is the row drawn when Labels is empty; "" draws no row.
	Empty string
}

// FilterListRows are the rows a FilterListView draws and the ones that are
// styled apart from the rest. SelectedRow, StatusRow and EmptyRow index
// Lines, or are -1 when that row is not drawn.
type FilterListRows struct {
	Lines       []string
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

// Rows lays the view out in exactly height rows of width cells: the header,
// the status row, the window of labels around the selection, then blank rows.
func (v FilterListView) Rows(width, height int) FilterListRows {
	rows := FilterListRows{SelectedRow: -1, StatusRow: -1, EmptyRow: -1}
	if height <= 0 {
		return rows
	}
	lines := []string{v.Header}
	if v.Status != "" && height > 1 {
		rows.StatusRow = len(lines)
		lines = append(lines, "  "+v.Status)
	}
	// pickerWindow sizes the list as a pane under one header row; the status
	// row, when drawn, takes one more row off that pane.
	listPane := height - len(lines) + 1
	switch {
	case listPane <= 1:
	case len(v.Labels) > 0:
		rows.SelectedRow = len(lines) - 1 + PickerSelectedLine(v.Selected, len(v.Labels), listPane)
		start, end := v.LabelWindow(len(v.Labels), height)
		selected := DrawnSelection(v.Selected, len(v.Labels))
		for i := start; i < end; i++ {
			prefix := "  "
			if i == selected {
				prefix = PickerSelectedPrefix
			}
			lines = append(lines, prefix+v.Labels[i])
		}
	case v.Empty != "":
		rows.EmptyRow = len(lines)
		lines = append(lines, "  "+v.Empty)
	}
	rows.Lines = PadPaneLines(lines, width, height)
	return rows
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
