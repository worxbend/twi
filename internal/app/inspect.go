package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/twitch"
)

func inspectView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, layout, overlayPaneSpec{
		icon:   m.paneIcon(paneInspect),
		title:  "Inspect",
		accent: m.frameAccent(),
		pane:   layout.overlay,
		lines: func(width, height int) []string {
			return widget.PadRows(inspectLines(m, width, height), width, height)
		},
	})
}

func inspectLines(m shellModel, width, height int) []string {
	if height <= 0 {
		return nil
	}
	message, ok := selectedInspectMessage(m)
	if !ok {
		return widget.InspectEmptyLines(width, height)
	}
	return widget.InspectMessageLines(message, activeChannelState(m).timeline.tagsForInspect(message), width, height)
}

func selectedInspectMessage(m shellModel) (twitch.ChatMessage, bool) {
	selectedID := replyMessageID(activeChannelState(m).composer.replyTo)
	if strings.TrimSpace(selectedID) == "" {
		return twitch.ChatMessage{}, false
	}
	return activeChannelState(m).timeline.find(selectedID)
}
