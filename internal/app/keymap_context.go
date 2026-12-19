package app

import "github.com/worxbend/twi/internal/app/widget"

// keyContextFor is the surface that has the keys: an open overlay with keys
// of its own first, then an active tab with keys of its own, then a focused
// sidebar or composer on the chat tab; otherwise the global keys.
func keyContextFor(overlay overlayKind, tab shellTab, focus shellFocus) widget.KeyContext {
	panel, open := overlayPanelFor(overlay)
	tabSpec, hasTab := tabSpecFor(tab)
	switch {
	case open && panel.keys != widget.KeyContextGlobal && (panel.handleKey != nil || (tab == tabChat && focus == focusChat)):
		return panel.keys
	case hasTab && tabSpec.keyContext != widget.KeyContextGlobal:
		return tabSpec.keyContext
	case !tabSpec.fullBody && focus == focusSidebar:
		return widget.KeyContextSidebar
	case !tabSpec.fullBody && focus == focusComposer:
		return widget.KeyContextComposer
	}
	return widget.KeyContextGlobal
}
