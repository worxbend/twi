package app

func scrollBy(m *shellModel, delta int) {
	if delta == 0 {
		return
	}
	activeChannelState(*m).timeline.scrollOffset += delta
	clampScroll(m)
}

func clampScroll(m *shellModel) {
	active := activeChannelState(*m)
	if active.timeline.scrollOffset <= 0 {
		// maxScrollOffset is never negative, so the live tail needs no
		// backlog row count: skipping it keeps per-message cost flat.
		active.timeline.scrollOffset = 0
		return
	}
	active.timeline.scrollOffset = min(active.timeline.scrollOffset, maxScrollOffset(*m))
}

func maxScrollOffset(m shellModel) int {
	layout := m.layout()
	visible := layout.chat.contentHeight
	total := chatRowCount(m, layout)
	if visible <= 0 || total <= visible {
		return 0
	}
	return total - visible
}

// visibleRows returns the height-row window of rows ending scrollOffset rows
// above the bottom. The window math is chatWindowStart's, shared so the
// renderer and the mouse hit-tester cannot drift apart.
func visibleRows(rows []string, height, scrollOffset int) []string {
	if height <= 0 || len(rows) == 0 {
		return nil
	}
	if len(rows) <= height {
		return rows
	}

	start := chatWindowStart(len(rows), height, scrollOffset)
	return rows[start : start+height]
}
