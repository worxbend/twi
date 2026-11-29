package app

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
func (m *shellModel) openOverlay(kind overlayKind) {
	if m.overlays.active != kind {
		m.closeOverlay(m.overlays.active)
	}
	m.overlays.active = kind
}

// closeOverlay closes kind and resets its state, if kind is the open overlay.
func (m *shellModel) closeOverlay(kind overlayKind) {
	if m.overlays.active != kind {
		return
	}
	switch kind {
	case overlayPalette:
		m.overlays.palette = commandPaletteState{}
	case overlayTheme:
		// Abandoning the picker without Enter reverts the live preview, the
		// same as Esc; otherwise the unsaved theme would stick.
		m.theme = m.overlays.themeSettings.originalPalette
		m.overlays.themeSettings = themeSettingsState{}
	case overlayEmotes:
		m.overlays.emotePicker = emotePickerState{}
	case overlayChannels:
		m.overlays.channelPicker = channelPickerState{}
	case overlayCategory:
		// Bumping the generation discards a debounce tick or search response
		// from the closing session when it lands, instead of letting it
		// mutate a reopened picker.
		m.overlays.categoryPicker = categoryPickerState{generation: m.overlays.categoryPicker.generation + 1}
	}
	m.overlays.active = overlayNone
}
