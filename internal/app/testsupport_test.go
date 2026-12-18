package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"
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
	for i := range count {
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

// useUTCLocal pins time.Local to UTC for the test, because timestamps render
// in the local zone and goldens must not depend on the machine's TZ. Call it
// only from sequential tests: parallel tests start after every sequential
// test has returned, so the swap and its cleanup never race with them.
func useUTCLocal(t testing.TB) {
	t.Helper()
	saved := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = saved })
}

// assertViewFits enforces the core TUI layout contract: the view is exactly
// height lines tall (skipped when height is 0) and no line is wider than
// width cells.
func assertViewFits(t testing.TB, view string, width, height int) {
	t.Helper()
	if height > 0 {
		if got := lineCount(view); got != height {
			t.Fatalf("view line count = %d, want %d:\n%s", got, height, view)
		}
	}
	for i, line := range strings.Split(strings.TrimSuffix(view, "\n"), "\n") {
		if got := lipgloss.Width(line); got > width {
			t.Fatalf("line %d width = %d, want <= %d:\n%s", i+1, got, width, view)
		}
	}
}

// assertLinesExactWidth checks that every line of view, including any empty
// line after a trailing newline, is exactly width cells wide.
func assertLinesExactWidth(t *testing.T, view string, width int) {
	t.Helper()
	for i, line := range strings.Split(view, "\n") {
		if got := lipgloss.Width(line); got != width {
			t.Fatalf("line %d width = %d, want %d:\n%s", i+1, got, width, view)
		}
	}
}

// visibleChatPage returns the chat rows currently on screen, which is what
// "the visible scrolled page" means for scroll-stability assertions.
func visibleChatPage(h *shellHarness) string {
	layout := harnessLayout(h)
	rows := visibleRows(chatRows(h.m, layout), layout.chat.contentHeight, h.scroll())
	return strings.Join(rows, "\n")
}
