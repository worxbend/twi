package app

import (
	"strings"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

type composerReplyContext struct {
	MessageID string
	Author    string
	Text      string
}

func (m *shellModel) selectReplyMessage(delta int) {
	messages := m.replyableMessages()
	if len(messages) == 0 {
		return
	}

	index := -1
	state := m.activeChannelState()
	currentID := replyMessageID(state.composer.replyTo)
	for i, message := range messages {
		if message.ID == currentID {
			index = i
			break
		}
	}
	if index == -1 {
		if delta < 0 {
			index = len(messages) - 1
		} else {
			index = 0
		}
	} else {
		index += delta
		if index < 0 {
			index = 0
		}
		if index >= len(messages) {
			index = len(messages) - 1
		}
	}

	state.composer.replyTo = replyContextFromMessage(messages[index])
}

func (m *shellModel) startReplyMode() {
	state := m.activeChannelState()
	if state.composer.replyTo == nil {
		m.selectReplyMessage(-1)
	}
	if state.composer.replyTo != nil {
		m.focus = focusComposer
	}
}

func (m shellModel) replyableMessages() []twitch.ChatMessage {
	active := m.activeChannelState()
	messages := make([]twitch.ChatMessage, 0, len(active.messages)+len(active.activeOrder))
	for _, message := range active.messages {
		if strings.TrimSpace(message.ID) != "" && m.messageVisibleForState(active, message) {
			messages = append(messages, message)
		}
	}
	for _, id := range active.activeOrder {
		message, ok := active.activeMessages[id]
		if !ok || strings.TrimSpace(message.ID) == "" || !m.messageVisibleForState(active, message) {
			continue
		}
		messages = append(messages, message)
	}
	return messages
}

func replyContextFromMessage(message twitch.ChatMessage) *composerReplyContext {
	author := displayReplyAuthor(message)
	text := compactReplyText(message.Text)
	if text == "" && len(message.Fragments) > 0 {
		var builder strings.Builder
		for _, fragment := range message.Fragments {
			builder.WriteString(fragment.Text)
		}
		text = compactReplyText(builder.String())
	}
	return &composerReplyContext{
		MessageID: message.ID,
		Author:    author,
		Text:      text,
	}
}

func displayReplyAuthor(message twitch.ChatMessage) string {
	if message.DisplayName != "" {
		return message.DisplayName
	}
	if message.AuthorLogin != "" {
		return message.AuthorLogin
	}
	return "unknown"
}

func compactReplyText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func (m shellModel) replyContextLine(width int) string {
	reply := m.activeChannelState().composer.replyTo
	if reply == nil {
		return ""
	}
	line := " Replying to " + redactDiagnosticText(replyAuthor(reply))
	if reply.Text != "" {
		line += ": " + redactDiagnosticText(reply.Text)
	}
	return termtext.Fit(line, clampMin(width, 1))
}
