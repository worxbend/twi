package app

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/twitch"
)

type appFakeClock struct {
	now time.Time
}

func (c *appFakeClock) Now() time.Time {
	return c.now
}

func (c *appFakeClock) Add(d time.Duration) {
	c.now = c.now.Add(d)
}

// errNetworkUnavailable is the shared send failure queued by tests that
// assert how the composer surfaces a network error.
var errNetworkUnavailable = errors.New("network unavailable")

func mockIncomingMessage(channel, id, text string) twitch.ChatMessage {
	return twitch.ChatMessage{
		ID:          id,
		Channel:     channel,
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 10, 0, time.UTC),
		AuthorLogin: "viewer",
		DisplayName: "viewer",
		Text:        text,
		Type:        twitch.MessageTypeChat,
	}
}

func raidSystemEventMessage(channel string) twitch.ChatMessage {
	return twitch.ChatMessage{
		ID:            "raid-1",
		Channel:       channel,
		Timestamp:     time.Date(2026, 7, 2, 20, 0, 11, 0, time.UTC),
		DisplayName:   "raider",
		Text:          "15 raiders from raider joined",
		Type:          twitch.MessageTypeNotice,
		SystemEventID: "raid",
	}
}

func lineCount(value string) int {
	value = strings.TrimSuffix(value, "\n")
	if value == "" {
		return 0
	}
	return strings.Count(value, "\n") + 1
}

func numberedMockMessages(channel string, count int) []twitch.ChatMessage {
	startedAt := time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)
	messages := make([]twitch.ChatMessage, 0, count)
	for i := 0; i < count; i++ {
		messages = append(messages, twitch.ChatMessage{
			ID:          fmt.Sprintf("mock-%02d", i),
			Channel:     channel,
			Timestamp:   startedAt.Add(time.Duration(i) * time.Second),
			AuthorLogin: "viewer",
			DisplayName: "viewer",
			Text:        fmt.Sprintf("message-%02d", i),
			Type:        twitch.MessageTypeChat,
		})
	}
	return messages
}

func messagesContainText(messages []twitch.ChatMessage, text string) bool {
	for _, message := range messages {
		if strings.Contains(message.Text, text) {
			return true
		}
	}
	return false
}

func lipglossWidth(value string) int {
	return lipgloss.Width(value)
}

// visibleChatPage returns the chat rows currently on screen, which is what
// "the visible scrolled page" means for scroll-stability assertions.
func visibleChatPage(model shellModel) string {
	layout := model.layout()
	rows := visibleRows(model.chatRows(layout), layout.chatContentHeight, model.activeChannelState().scrollOffset)
	return strings.Join(rows, "\n")
}
