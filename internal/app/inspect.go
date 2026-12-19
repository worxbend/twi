package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/twitch"
)

func inspectView(m shellModel, layout shellLayout) string {
	return renderOverlayPane(m, layout, overlayPaneSpec{
		icon:   chrome.PaneIcon(chrome.PaneInspect),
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

// copySelectedMessage copies target from the selected message through Bubble
// Tea's write-only OSC 52 SetClipboard command, after ADR 0012 sanitisation
// and secret redaction. It never requests a clipboard read.
func copySelectedMessage(m *shellModel, target widget.CopyTarget) tea.Cmd {
	message, ok := selectedInspectMessage(*m)
	if !ok {
		m.settings.notice = widget.StatusNotice{Kind: widget.NoticeInfo, Text: "copy: no message selected", At: m.now()}
		return nil
	}
	payload, notice, ok := widget.CopyPayload(message, target)
	if !ok {
		m.settings.notice = widget.StatusNotice{Kind: widget.NoticeInfo, Text: notice, At: m.now()}
		return nil
	}
	m.settings.notice = widget.StatusNotice{Kind: widget.NoticeSuccess, Text: notice, At: m.now()}
	return tea.SetClipboard(payload)
}
