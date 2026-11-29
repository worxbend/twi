package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

func (m shellModel) chatView(layout shellLayout) string {
	rows := m.visibleChatRows(layout)

	if len(rows) < layout.chat.contentHeight {
		for len(rows) < layout.chat.contentHeight {
			rows = append(rows, "")
		}
	}

	content := strings.Join(rows, "\n")
	if !layout.chat.framed {
		return fitBlock(content, layout.chatWidth, layout.chat.height)
	}

	title := "Chat · #" + m.activeChannelName() + " · " + m.activeChatterLabel()
	if m.channels.empty() {
		title = "Chat"
	}
	return m.renderPane(paneSpec{
		icon:          "💬",
		title:         title,
		content:       content,
		width:         layout.chatWidth,
		contentHeight: layout.chat.contentHeight,
		padding:       1,
		accent:        m.theme.Accent,
		focused:       m.focus == focusChat && !m.anyOverlayOpen(),
	})
}

func (m shellModel) emptyFilterRow(width int) string {
	active := m.activeChannelState()
	summary := active.messageFilters.summary()
	hidden := len(active.timeline.messages) + len(active.timeline.activeOrder)
	detail := "no messages yet"
	if hidden > 0 {
		detail = fmt.Sprintf("no matching messages (%d hidden)", hidden)
	}
	return termtext.Fit(" filter: "+summary+" - "+detail, width)
}
