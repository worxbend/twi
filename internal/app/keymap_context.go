package app

// keyContextFor is the surface that has the keys: an open overlay with keys
// of its own first, then the Stream Info tab, then a focused sidebar;
// otherwise the chat view.
func keyContextFor(overlay overlayKind, tab shellTab, focus shellFocus) keyContext {
	panel, open := overlayPanelFor(overlay)
	switch {
	case open && panel.keys != keyContextGlobal:
		return panel.keys
	case tab == tabStreamInfo:
		return keyContextStreamInfo
	case focus == focusSidebar:
		return keyContextSidebar
	}
	return keyContextGlobal
}
