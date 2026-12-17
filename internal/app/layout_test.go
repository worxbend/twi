package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMockShellNarrowLayoutStaysWithinBounds(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	h.setComposer("hello 😀 表")
	harnessSeedSettled(h, append(h.messages(), twitch.ChatMessage{
		ID:          "wide",
		Channel:     "example",
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 10, 0, time.UTC),
		AuthorLogin: "wide",
		DisplayName: "wide",
		Text:        "emoji 😀 and CJK 表 stay inside",
		Type:        twitch.MessageTypeChat,
	}))

	h.resize(24, 8)
	view := h.view()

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
			h := newMockHarness(t, "example", config.Default(), nil)
			h.setComposer("😀表")

			h.resize(width, 8)
			view := h.view()

			assertViewFits(t, view, width, 8)
		})
	}
}
