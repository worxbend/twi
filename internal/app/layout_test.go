package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMockShellNarrowLayoutStaysWithinBounds(t *testing.T) {
	model := newMockModel("example", config.Default())
	model.activeChannelState().composer.text = "hello 😀 表"
	model.activeChannelState().timeline.seedSettled(append(model.activeChannelState().timeline.messages, twitch.ChatMessage{
		ID:          "wide",
		Channel:     "example",
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 10, 0, time.UTC),
		AuthorLogin: "wide",
		DisplayName: "wide",
		Text:        "emoji 😀 and CJK 表 stay inside",
		Type:        twitch.MessageTypeChat,
	}))

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 24, Height: 8})
	view := ansi.Strip(updated.View().Content)

	assertViewFits(t, view, 24, 8)
	for _, notWant := range []string{"animation=", "images=", "mock source ready"} {
		if strings.Contains(view, notWant) {
			t.Fatalf("narrow view contains nonessential status text %q:\n%s", notWant, view)
		}
	}
	for _, want := range []string{"#example connected", "hello"} {
		if !strings.Contains(view, want) {
			t.Fatalf("narrow view missing %q:\n%s", want, view)
		}
	}
}

func TestMockShellTinyWidthsDoNotExceedWindowWidth(t *testing.T) {
	for width := 1; width <= 5; width++ {
		t.Run(fmt.Sprintf("width-%d", width), func(t *testing.T) {
			model := newMockModel("example", config.Default())
			model.activeChannelState().composer.text = "😀表"

			updated, _ := model.Update(tea.WindowSizeMsg{Width: width, Height: 8})
			view := ansi.Strip(updated.View().Content)

			assertViewFits(t, view, width, 8)
		})
	}
}
