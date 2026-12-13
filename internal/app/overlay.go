package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
)

// anyOverlayOpen reports whether a modal overlay (command palette, inspect
// panel, theme settings, emote picker, channel picker, or category picker)
// currently covers the chat/composer view. Widgets use this instead of checking each overlay
// flag individually.
func anyOverlayOpen(m shellModel) bool {
	return m.overlays.active != overlayNone
}

func padPaneLines(lines []string, width, height int) []string {
	return widget.PadPaneLines(lines, width, height)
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
func renderOverlayPane(m shellModel, layout shellLayout, spec overlayPaneSpec) string {
	width := max(layout.width, 1)
	// A framed pane spends two columns per side on border and padding.
	contentWidth := width
	if spec.pane.framed {
		contentWidth = max(width-4, 1)
	}
	content := strings.Join(spec.lines(contentWidth, spec.pane.contentHeight), "\n")
	if !spec.pane.framed {
		return fitBlock(content, width, spec.pane.height)
	}
	return renderPane(m, paneSpec{
		icon:          spec.icon,
		title:         spec.title,
		content:       content,
		width:         width,
		contentHeight: spec.pane.contentHeight,
		padding:       1,
		accent:        spec.accent,
		focused:       true,
	})
}
