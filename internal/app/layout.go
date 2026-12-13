package app

import (
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/render"
)

// This file holds the shell's layout pass. Everything the shell draws is
// sized once per frame, before any rendering happens, by shellModel.layout.
// Keeping that measurement apart from the drawing gives one answer to "how
// big is the chat pane?" that the renderer, the mouse hit tests, and the
// scroll clamps all share.

// shellLayout is the finished measurement of one frame: how many rows and
// columns each region of the window gets, and whether each pane is drawn with
// a border. Every view function reads these numbers instead of measuring the
// terminal itself, so the panes agree on where their edges are.
//
// A "content" height excludes the pane's own border rows; a "framed" flag says
// whether that border is drawn at all, which the narrowest terminals turn off.
type shellLayout struct {
	width         int
	tabBarHeight  int
	statusHeight  int
	chat          paneGeometry
	chatWidth     int
	sidebarWidth  int
	activityWidth int
	// overlay is the one overlay pane sized this frame, and overlayKind names
	// it; overlayKind is overlayNone when no overlay got any rows.
	overlay     paneGeometry
	overlayKind overlayKind
	// body is the chat pane's geometry once a full-width tab took it over,
	// and bodyTab names that tab; bodyTab is tabChat when none did.
	body           paneGeometry
	bodyTab        shellTab
	composerHeight int
	composerFramed bool
	helpHeight     int
}

func (m shellModel) layout() shellLayout {
	width, height := max(m.width, 1), max(m.height, 1)
	layout := shellLayout{width: width, chatWidth: width, tabBarHeight: 1, statusHeight: 1, helpHeight: 1}
	if height == 1 {
		layout.tabBarHeight, layout.helpHeight = 0, 0
		return layout
	}

	tabSpec, _ := tabSpecFor(m.activeTab)
	remaining := sizeHelpAndComposer(m, &layout, height, tabSpec.fullBody)

	// The overlay panes other than full-screen pages all occupy the same
	// strip above the composer. Only one overlay is ever open, so only it is
	// sized.
	if panel, open := overlayPanelFor(m.overlays.active); open && !panel.fullScreen && remaining >= 4 {
		if pane := sizeOverlayPane(remaining, height, width, panel.tallHeight); pane.height > 0 {
			layout.overlay, layout.overlayKind = pane, m.overlays.active
			remaining -= pane.height
		}
	}

	sizeHorizontalColumns(m, &layout, height, remaining)
	if tabSpec.fullBody {
		layout.takeBodyFromChat(width, m.activeTab)
	}
	return layout
}

func sizeHelpAndComposer(m shellModel, layout *shellLayout, height int, fullBody bool) int {
	if m.helpExpanded {
		// The expanded help has four lines; taller terminals show all of
		// them, shorter ones keep the most important prefix.
		switch {
		case height >= 18:
			layout.helpHeight = 4
		case height >= 14:
			layout.helpHeight = 3
		case height >= 10:
			layout.helpHeight = 2
		}
	}
	if !fullBody {
		layout.composerHeight = 4
		if activeChannelState(m).composer.replyTo != nil {
			layout.composerHeight++
		}
		layout.composerFramed = layout.width >= 8
		if height < 10 {
			layout.composerHeight = 3
		}
	}

	remaining := height - layout.tabBarHeight - layout.statusHeight - layout.helpHeight - layout.composerHeight
	if remaining < 3 && layout.composerHeight > 3 {
		layout.composerHeight = 3
		remaining = height - layout.tabBarHeight - layout.statusHeight - layout.helpHeight - layout.composerHeight
	}
	if remaining < 1 && layout.helpHeight > 0 {
		layout.helpHeight = 0
		remaining = height - layout.tabBarHeight - layout.statusHeight - layout.composerHeight
	}
	if remaining < 1 && layout.composerHeight > 0 {
		layout.composerHeight = max(height-layout.tabBarHeight-layout.statusHeight, 0)
		layout.composerFramed = layout.composerHeight >= 3 && layout.width >= 8
		remaining = height - layout.tabBarHeight - layout.statusHeight - layout.composerHeight
	}
	return remaining
}

func sizeHorizontalColumns(m shellModel, layout *shellLayout, height, remaining int) {
	chatHeight := max(remaining, 0)
	layout.activityWidth = activityWidthFor(m, layout.width, chatHeight)
	layout.sidebarWidth = sidebarWidth(m, layout.width, chatHeight, layout.activityWidth)
	layout.chatWidth = max(layout.width-layout.sidebarWidth-layout.activityWidth, 1)
	// The border is decided at the measured height; leftover rows only grow
	// the pane below.
	chatFramed := chatHeight >= 3 && layout.width >= 5
	used := layout.tabBarHeight + layout.statusHeight + chatHeight + layout.overlay.height + layout.composerHeight + layout.helpHeight
	if used < height {
		chatHeight += height - used
	}
	layout.chat = newPaneGeometry(chatHeight, chatFramed)
}

// columnContentHeight is the content row count of the sidebar and activity
// columns, which stand beside the chat pane and share its rows.
func (l shellLayout) columnContentHeight() int {
	return max(l.chat.height-2, 0)
}

// takeBodyFromChat hands the chat pane's geometry to a tab that draws across
// the full width of the body -- Stream Info and Misc -- and clears the chat
// pane along with the sidebar and activity columns, none of which those tabs
// show.
func (l *shellLayout) takeBodyFromChat(width int, tab shellTab) {
	if l.chat.height > 0 {
		l.body, l.bodyTab = l.chat, tab
	}
	l.sidebarWidth = 0
	l.activityWidth = 0
	l.chatWidth = width
	l.chat = paneGeometry{}
}

// paneGeometry is the vertical geometry of one pane: how many rows it
// occupies, whether it is drawn with a border, and how many rows are left
// for its contents once that border is accounted for. It is shared by the
// chat pane, the overlay panes and the body tabs that take over the chat
// pane's rows.
type paneGeometry struct {
	height        int
	framed        bool
	contentHeight int
}

// newPaneGeometry derives the content rows from a pane's height: a framed
// pane loses two rows to its border.
func newPaneGeometry(height int, framed bool) paneGeometry {
	contentHeight := height
	if framed {
		contentHeight = height - 2
	}
	return paneGeometry{height: height, framed: framed, contentHeight: max(contentHeight, 0)}
}

// sizeOverlayPane sizes one of the overlay panes that share the strip above
// the composer.
//
// remaining is the rows still unclaimed by the panes around it, height and
// width are the terminal's, and tallHeight is the size the pane grows to when
// the terminal is tall enough to afford it. The pane always leaves at least
// one row for the chat behind it, and collapses to nothing rather than
// rendering shorter than the three rows a bordered pane needs.
func sizeOverlayPane(remaining, height, width, tallHeight int) paneGeometry {
	paneHeight := 5
	if height >= 18 {
		paneHeight = tallHeight
	}
	if paneHeight > remaining-1 {
		paneHeight = remaining - 1
	}
	if paneHeight < 3 {
		paneHeight = 0
	}
	return newPaneGeometry(paneHeight, paneHeight >= 3 && width >= 5)
}

func sidebarWidth(m shellModel, width, chatHeight, activityWidth int) int {
	if !sidebarVisibleFor(m, width, chatHeight) {
		return 0
	}
	fallback := sidebarNormalSize
	if width >= 112 {
		fallback = sidebarWideSize
	}
	// The activity column is measured first and passed in as the competing
	// pane, so the two can never together starve chat.
	bounds := paneWidthBounds{override: m.panes.sidebarWidthOverride, fallback: fallback, minimum: sidebarMinSize, maximum: sidebarMaxSize}
	return paneWidthOrDefault(bounds, width, activityWidth)
}

// activityWidthFor decides the right-hand activity log column's width.
// Unlike the left channel sidebar, it doesn't need multiple channels to be
// useful (raids/subs/new followers matter even with one channel open), so
// it's gated only on having enough width and chat vertical room.
func activityWidthFor(m shellModel, width, chatHeight int) int {
	if !activityVisibleFor(m, width, chatHeight) {
		return 0
	}
	fallback := activityLogNormalSize
	if width >= 140 {
		fallback = activityLogWideSize
	}
	bounds := paneWidthBounds{override: m.panes.activityWidthOverride, fallback: fallback, minimum: activityMinSize, maximum: activityMaxSize}
	return paneWidthOrDefault(bounds, width, 0)
}

func chatRowWidth(m shellModel, layout shellLayout) int {
	rowWidth := layout.chatWidth
	if layout.chat.framed {
		rowWidth = layout.chatWidth - 4
	}
	return max(rowWidth, 1)
}

// chatContentTooNarrow reports that the message column is below
// render.MinimumWidth. Rows clamps up to that width, so painting the
// transcript here would drop every colour.
func chatContentTooNarrow(m shellModel, layout shellLayout) bool {
	return chatMessageContentWidth(m, layout) < render.MinimumWidth
}

func chatMessageContentWidth(m shellModel, layout shellLayout) int {
	rowWidth := chatRowWidth(m, layout)
	return max(rowWidth-widget.MessageGutterWidth(rowWidth), 1)
}
