package widget

// Pane geometry is the arithmetic every pane shares: how wide a side column
// may grow before chat suffers, how many rows and columns a border leaves for
// contents, and how tall an overlay strip gets. It is pure, so the layout
// pass in internal/app and its tests agree on one answer.

// MinChatWidthAfterPanes is the chat column the side panes must leave
// behind. Below this, messages wrap into an unreadable ribbon, so a resize
// stops here rather than honoring the request.
const MinChatWidthAfterPanes = 32

// ClampPaneWidth keeps a side pane between minimum and maximum and inside
// what a terminal totalWidth cells wide can spare once the other side pane
// has taken otherPaneWidth. A terminal that cannot afford even the minimum
// leaves the pane at its floor, and the layout decides to drop it entirely.
func ClampPaneWidth(want, minimum, maximum, totalWidth, otherPaneWidth int) int {
	want = min(max(want, minimum), maximum)
	affordable := totalWidth - otherPaneWidth - MinChatWidthAfterPanes
	return max(min(want, affordable), minimum)
}

// PaneWidthBounds is one side pane's sizing inputs: the user's Override (0
// for none), the responsive Fallback, and the Minimum and Maximum it is
// clamped to.
type PaneWidthBounds struct {
	Override, Fallback, Minimum, Maximum int
}

// Resolve picks Override over Fallback and clamps the result with
// ClampPaneWidth, so chat keeps MinChatWidthAfterPanes on narrow terminals.
func (b PaneWidthBounds) Resolve(totalWidth, otherPaneWidth int) int {
	want := b.Fallback
	if b.Override > 0 {
		want = b.Override
	}
	return ClampPaneWidth(want, b.Minimum, b.Maximum, totalWidth, otherPaneWidth)
}

// PaneContentHeight is the rows a pane height rows tall leaves for its
// contents: a framed pane loses two rows to its border. It is never negative.
func PaneContentHeight(height int, framed bool) int {
	if framed {
		height -= 2
	}
	return max(height, 0)
}

// PaneContentWidth is the columns a pane width cells wide leaves for its
// contents: a framed pane spends two columns per side on border and padding.
// It is at least 1.
func PaneContentWidth(width int, framed bool) int {
	if framed {
		width -= 4
	}
	return max(width, 1)
}

// OverlayPaneHeight sizes one of the overlay panes that share the strip above
// the composer.
//
// remaining is the rows still unclaimed by the panes around it,
// terminalHeight is the terminal's, and tallHeight is the size the pane grows
// to when the terminal is tall enough to afford it. The pane always leaves at
// least one row for the chat behind it, and collapses to 0 rather than
// rendering shorter than the three rows a bordered pane needs.
func OverlayPaneHeight(remaining, terminalHeight, tallHeight int) int {
	height := 5
	if terminalHeight >= 18 {
		height = tallHeight
	}
	height = min(height, remaining-1)
	if height < 3 {
		return 0
	}
	return height
}
