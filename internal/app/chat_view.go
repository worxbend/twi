package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/termtext"
)

func chatView(m shellModel, layout shellLayout) string {
	rows := visibleChatRows(m, layout)
	// A framed pane fills these empty rows with its surface on the fast path.
	for len(rows) < layout.chat.contentHeight {
		rows = append(rows, "")
	}

	content := strings.Join(rows, "\n")
	if !layout.chat.framed {
		return fitBlock(content, layout.chatWidth, layout.chat.height)
	}

	title := "Chat · #" + activeChannelName(m) + " · " + activeChatterLabel(m)
	if m.channels.empty() {
		title = "Chat"
	}
	return renderPane(m, chrome.PaneSpec{
		Icon:          chrome.PaneIcon(chrome.PaneChat),
		Title:         title,
		Content:       content,
		Width:         layout.chatWidth,
		ContentHeight: layout.chat.contentHeight,
		Padding:       1,
		Accent:        m.frameAccent(),
		Focused:       m.focus == focusChat && !anyOverlayOpen(m),
	})
}

func emptyFilterRow(m shellModel, width int) string {
	active := activeChannelState(m)
	summary := active.messageFilters.Summary()
	hidden := len(active.timeline.messages) + len(active.timeline.activeOrder)
	detail := "no messages yet"
	if hidden > 0 {
		detail = fmt.Sprintf("no matching messages (%d hidden)", hidden)
	}
	return termtext.Fit(" filter: "+summary+" - "+detail, width)
}
