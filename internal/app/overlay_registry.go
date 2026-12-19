package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
)

// overlayKind names one of the mutually exclusive overlays that can cover the
// chat view.
//
// It is a type rather than a bare string because openOverlay and closeOverlay
// are driven entirely by which one to act on, and the names did not visibly
// match the fields they guarded -- "emotes" kept m.emotePicker, "channels"
// kept m.channelPicker. A typo in an untyped literal compiles happily and
// closes the overlay that was just opened, which looks like the key press
// being ignored. With a named type the compiler catches it.
type overlayKind string

const (
	// overlayNone keeps nothing open: every overlay is closed.
	overlayNone     overlayKind = ""
	overlayPalette  overlayKind = "palette"
	overlayInspect  overlayKind = "inspect"
	overlayTheme    overlayKind = "theme"
	overlayEmotes   overlayKind = "emotes"
	overlayChannels overlayKind = "channels"
	overlayCategory overlayKind = "category"
)

// overlayStack is the state of the overlays that can cover the chat view.
// active names the one open overlay, or overlayNone; the others keep their
// closed state.
type overlayStack struct {
	active         overlayKind
	palette        commandPaletteState
	themeSettings  themeSettingsState
	emotePicker    emotePickerState
	channelPicker  channelPickerState
	categoryPicker categoryPickerState
}

// openOverlay makes kind the open overlay. Overlays are mutually exclusive,
// so whichever other one is open closes first.
func openOverlay(m *shellModel, kind overlayKind) {
	if m.overlays.active != kind {
		closeOverlay(m, m.overlays.active)
	}
	m.overlays.active = kind
}

// closeOverlay closes kind and resets its state, if kind is the open overlay.
func closeOverlay(m *shellModel, kind overlayKind) {
	if m.overlays.active != kind {
		return
	}
	if panel, ok := overlayPanelFor(kind); ok && panel.reset != nil {
		panel.reset(m)
	}
	m.overlays.active = overlayNone
}

// overlayPanel is one overlay's entry in the registry: how the layout sizes
// it and what the keyboard, mouse, paste and view routing call while it is
// open. A nil handler leaves that input to the rest of the shell.
type overlayPanel struct {
	// fullScreen marks a page that replaces the dashboard, rather than a
	// strip docked above the composer.
	fullScreen bool
	// tallHeight is the strip's height on a terminal tall enough to afford it.
	tallHeight int
	// reset returns the overlay's state to closed.
	reset     func(m *shellModel)
	handleKey func(m *shellModel, msg tea.KeyPressMsg) tea.Cmd
	// rows is the list a click selects from; choose runs the selection, as
	// enter does.
	rows        func(m *shellModel) overlayList
	choose      func(m *shellModel) tea.Cmd
	handlePaste func(m *shellModel, text string) tea.Cmd
	view        func(m shellModel, layout shellLayout) string
	// keys is the footer's key context while the overlay is open; global
	// leaves the footer to the surface underneath.
	keys widget.KeyContext
}

// overlayTallHeight is the height a strip overlay grows to on a terminal tall
// enough to afford it.
const overlayTallHeight = 7

// overlayPanelFor is the overlay registry. Adding an overlay means its own
// file plus one case here.
func overlayPanelFor(kind overlayKind) (overlayPanel, bool) {
	switch kind {
	case overlayPalette:
		return overlayPanel{tallHeight: overlayTallHeight, keys: widget.KeyContextPicker, reset: func(m *shellModel) { m.overlays.palette = commandPaletteState{} },
			handleKey: handleCommandPaletteKey, choose: executeCommandPaletteSelection,
			rows: func(m *shellModel) overlayList {
				return overlayList{FilterList: &m.overlays.palette.FilterList, count: len(visibleCommandPaletteCommands(*m)), headerRows: 1}
			},
			handlePaste: pasteIntoCommandPalette, view: commandPaletteView}, true
	case overlayInspect:
		return overlayPanel{tallHeight: overlayTallHeight, keys: widget.KeyContextInspect, view: inspectView}, true
	case overlayTheme:
		return overlayPanel{fullScreen: true, reset: resetThemeSettings, handleKey: handleThemeSettingsKey,
			view: func(m shellModel, _ shellLayout) string { return themeSettingsPageView(m) }}, true
	case overlayEmotes:
		return overlayPanel{tallHeight: overlayTallHeight, keys: widget.KeyContextPicker, reset: func(m *shellModel) { m.overlays.emotePicker = emotePickerState{} },
			handleKey: handleEmotePickerKey, choose: executeEmotePickerSelection,
			rows: func(m *shellModel) overlayList {
				return overlayList{FilterList: &m.overlays.emotePicker.FilterList, count: len(visibleEmotePickerEntries(*m)), headerRows: 1}
			},
			handlePaste: pasteIntoEmotePicker, view: emotePickerView}, true
	case overlayChannels:
		return overlayPanel{tallHeight: channelPickerTallHeight, keys: widget.KeyContextPicker, reset: func(m *shellModel) { m.overlays.channelPicker = channelPickerState{} },
			handleKey: handleChannelPickerKey, choose: commitChannelPickerSelection,
			rows: func(m *shellModel) overlayList {
				picker := &m.overlays.channelPicker
				return overlayList{FilterList: &picker.FilterList, count: len(channelPickerEntries(*m)),
					headerRows: chrome.FilterListHeaderRows(picker.status(m.followedChannels))}
			},
			handlePaste: pasteIntoChannelPicker, view: channelPickerView}, true
	case overlayCategory:
		return overlayPanel{tallHeight: overlayTallHeight, keys: widget.KeyContextPicker, reset: resetCategoryPicker, handleKey: handleCategoryPickerKey,
			handlePaste: pasteIntoCategoryPicker, view: categoryPickerView}, true
	}
	return overlayPanel{}, false
}
