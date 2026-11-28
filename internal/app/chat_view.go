package app

import (
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/termtext"
)

func (m shellModel) chatView(layout shellLayout) string {
	rows := m.visibleChatRows(layout)

	if len(rows) < layout.chatContentHeight {
		for len(rows) < layout.chatContentHeight {
			rows = append(rows, "")
		}
	}

	content := strings.Join(rows, "\n")
	if !layout.chatFramed {
		return fitBlock(content, layout.chatWidth, layout.chatHeight)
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
		contentHeight: layout.chatContentHeight,
		padding:       1,
		accent:        m.theme.Accent,
		focused:       m.focus == focusChat && !m.anyOverlayOpen(),
	})
}

func (m shellModel) emptyFilterRow(width int) string {
	active := m.activeChannelState()
	summary := active.messageFilters.summary()
	hidden := len(active.messages) + len(active.activeOrder)
	detail := "no messages yet"
	if hidden > 0 {
		detail = fmt.Sprintf("no matching messages (%d hidden)", hidden)
	}
	return termtext.Fit(" filter: "+summary+" - "+detail, width)
}
