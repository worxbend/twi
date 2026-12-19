package widget

const maxInputHistory = 50

// InputHistory keeps a bounded per-channel list of sent composer lines for
// up/down recall. Starting history navigation stashes the unsent draft so
// stepping back down past the newest sent line restores it unchanged.
type InputHistory struct {
	entries  []string
	index    int
	browsing bool
	stashed  string
}

// Record appends a non-empty sent line, skipping consecutive duplicates and
// bounding stored entries to maxInputHistory.
func (h *InputHistory) Record(text string) {
	if text == "" {
		return
	}
	if n := len(h.entries); n == 0 || h.entries[n-1] != text {
		if n >= maxInputHistory {
			copy(h.entries, h.entries[1:])
			h.entries[n-1] = text
		} else {
			h.entries = append(h.entries, text)
		}
	}
	h.ResetBrowse()
}

// ResetBrowse exits history navigation without discarding recorded entries.
func (h *InputHistory) ResetBrowse() {
	h.browsing = false
	h.index = len(h.entries)
	h.stashed = ""
}

// Previous steps older in sent history (up arrow). It returns the recalled
// line and true when the draft should be replaced.
func (h *InputHistory) Previous(current string) (string, bool) {
	if len(h.entries) == 0 {
		return "", false
	}
	if !h.browsing {
		h.browsing = true
		h.stashed = current
		h.index = len(h.entries) - 1
		return h.entries[h.index], true
	}
	if h.index > 0 {
		h.index--
		return h.entries[h.index], true
	}
	return h.entries[0], false
}

// Next steps newer in sent history (down arrow), restoring the stashed draft
// when moving past the newest entry.
func (h *InputHistory) Next() (string, bool) {
	if !h.browsing {
		return "", false
	}
	if h.index < len(h.entries)-1 {
		h.index++
		return h.entries[h.index], true
	}
	restored := h.stashed
	h.ResetBrowse()
	return restored, true
}
