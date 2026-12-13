package app

import (
	"strings"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

type composerReplyContext struct {
	MessageID string
	Author    string
	Text      string
}

func selectReplyMessage(m *shellModel, delta int) {
	messages := replyableMessages(*m)
	if len(messages) == 0 {
		return
	}

	index := -1
	state := activeChannelState(*m)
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

func startReplyMode(m *shellModel) {
	state := activeChannelState(*m)
	if state.composer.replyTo == nil {
		selectReplyMessage(m, -1)
	}
	if state.composer.replyTo != nil {
		m.focus = focusComposer
	}
}

func replyableMessages(m shellModel) []twitch.ChatMessage {
	active := activeChannelState(m)
	active.timeline.syncMentionLogin(m.settings.identity.Login)
	return active.timeline.replyable(func(_ twitch.ChatMessage, traits timeline.MessageTraits) bool {
		return active.messageFilters.Matches(traits)
	})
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

func replyContextLine(m shellModel, width int) string {
	reply := activeChannelState(m).composer.replyTo
	if reply == nil {
		return ""
	}
	line := " Replying to " + widget.RedactDiagnosticText(replyAuthor(reply))
	if reply.Text != "" {
		line += ": " + widget.RedactDiagnosticText(reply.Text)
	}
	return termtext.Fit(line, max(width, 1))
}
