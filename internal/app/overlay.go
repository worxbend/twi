package app

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

// anyOverlayOpen reports whether a modal overlay (command palette, inspect
// panel, theme settings, emote picker, channel picker, or category picker)
// currently covers the chat/composer view. Widgets use this instead of checking each overlay
// flag individually.
func (m shellModel) anyOverlayOpen() bool {
	return m.overlays.active != overlayNone
}

// padPaneLines fits lines to a pane exactly height rows tall and width cells
// wide, padding with blanks and truncating any overflow.
//
// Panes are drawn into a fixed rectangle, so a short list has to be filled out
// rather than left ragged -- otherwise whatever was on screen before shows
// through the gap.
func padPaneLines(lines []string, width, height int) []string {
	out := make([]string, 0, height)
	for i := range height {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, termtext.Fit(line, width))
	}
	return out
}

// fitBlock fits a multi-line block to exactly height rows of width cells.
func fitBlock(value string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(value, "\n")
	out := padPaneLines(lines, width, height)
	return strings.Join(out, "\n")
}

// pickerWindow decides which slice of a selectable list a pane should draw and
// which entry in it is highlighted.
//
// It returns the index to start drawing from and the selection to highlight,
// with an out-of-range selection folded back to the first entry: the lists
// behind these panes are refiltered as you type, so a selection can outlive
// the entry it pointed at. One row of the pane goes to the filter line above
// the list, which is why the window is one shorter than the pane.
func pickerWindow(selected, total, paneHeight int) (start, active int) {
	if selected < 0 || selected >= total {
		selected = 0
	}
	return paletteWindowStart(selected, total, paneHeight-1), selected
}

// overlayPaneSpec describes one overlay pane's chrome and how to fill it.
type overlayPaneSpec struct {
	icon  string
	title string
	// accent colors the border and title.
	accent string
	// pane is the geometry the layout gave this pane.
	pane paneGeometry
	// lines produces the pane's contents for the width and height actually
	// available, which differ from the pane's own once a border is drawn.
	lines func(width, height int) []string
}

// renderOverlayPane draws one of the overlay panes that share the strip above
// the composer.
//
// The five of them -- command palette, inspector, emote picker, channel
// picker, category picker -- had this written out once each, and the two
// visual decisions in it were therefore recorded five times: that a framed
// pane loses four columns to its border and padding, and that a pane too
// narrow to frame falls back to an unbordered block. Changing either meant
// finding all five.
func (m shellModel) renderOverlayPane(spec overlayPaneSpec) string {
	// A framed pane spends two columns per side on border and padding.
	contentWidth := m.width
	if spec.pane.framed {
		contentWidth = clampMin(m.width-4, 1)
	}
	content := strings.Join(spec.lines(contentWidth, spec.pane.contentHeight), "\n")
	if !spec.pane.framed {
		return fitBlock(content, m.width, spec.pane.height)
	}
	return m.renderPane(paneSpec{
		icon:          spec.icon,
		title:         spec.title,
		content:       content,
		width:         m.width,
		contentHeight: spec.pane.contentHeight,
		padding:       1,
		accent:        spec.accent,
		focused:       true,
	})
}
