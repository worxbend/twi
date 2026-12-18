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
			return widget.StyleFormLines(tokens(m), widget.PadFormLines(inspectLines(m, width, height), width, height), width)
		},
	})
}

// inspectLines is the selected message's diagnostics (one field past the
// rows, so a cut table knows it), or the hint to select one.
func inspectLines(m shellModel, width, height int) []widget.FormLine {
	message, ok := selectedInspectMessage(m)
	if !ok {
		return widget.InspectEmptyLines()
	}
	return widget.InspectLines(widget.InspectFields(message, activeChannelState(m).timeline.tagsForInspect(message), height+1), width, height)
}

func selectedInspectMessage(m shellModel) (twitch.ChatMessage, bool) {
	selectedID := replyMessageID(activeChannelState(m).composer.replyTo)
	if strings.TrimSpace(selectedID) == "" {
		return twitch.ChatMessage{}, false
	}
	return activeChannelState(m).timeline.find(selectedID)
}
