package app

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/twitch"
)

// TestChatTimestampsAdvanceWithAnimationOff covers the shell with no frame
// clock: animation off never ticks it, so the shell must still give the
// renderer a time to date messages from, the last Update's. Otherwise the
// row cache keeps serving the first relative timestamp a message was drawn
// with.
func TestChatTimestampsAdvanceWithAnimationOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := config.Default()
		cfg.UI.AnimationMode = "off"
		h := newMockHarness(t, "example", cfg, nil)
		h.resize(100, 30)
		message := mockIncomingMessage("example", "fresh", "hello there")
		message.Timestamp = time.Now()
		h.send(chatArrived(message))

		if row := chatRowWith(t, h.chatRows(), "hello there"); !strings.Contains(row, "now ") {
			t.Fatalf("new message row = %q, want the relative timestamp \"now\"", row)
		}
		synctest.Sleep(2 * time.Minute)
		later := mockIncomingMessage("example", "later", "anyone around")
		later.Timestamp = time.Now()
		h.send(chatArrived(later))
		if row := chatRowWith(t, h.chatRows(), "hello there"); !strings.Contains(row, "2m ") {
			t.Fatalf("row after an Update two minutes later = %q, want the relative timestamp \"2m\"", row)
		}
	})
}

func chatRowWith(t *testing.T, rows []string, text string) string {
	t.Helper()
	for _, row := range rows {
		if plain := ansi.Strip(row); strings.Contains(plain, text) {
			return plain
		}
	}
	t.Fatalf("no chat row contains %q in %q", text, rows)
	return ""
}

// TestChatContentWidths pins the UI-023 boundary. Below render.MinimumWidth
// the pane shows one "too narrow" line and hides the transcript. At and above
// it, the message is drawn and every painted row fills the pane width.
func TestChatContentWidths(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	harnessSeedSettled(h, []twitch.ChatMessage{{
		ID:          "narrow-1",
		Channel:     "example",
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC),
		AuthorLogin: "a",
		DisplayName: "a",
		Text:        "hi",
		Type:        twitch.MessageTypeChat,
	}})

	for contentWidth := 1; contentWidth <= 12; contentWidth++ {
		t.Run(fmt.Sprintf("content-%02d", contentWidth), func(t *testing.T) {
			layout, rowWidth := layoutWithContentWidth(contentWidth)
			if got := chatMessageContentWidth(h.m, layout); got != contentWidth {
				t.Fatalf("chatMessageContentWidth = %d, want %d", got, contentWidth)
			}

			rows := chatRows(h.m, layout)
			plain := ansi.Strip(strings.Join(rows, "\n"))
			if contentWidth < render.MinimumWidth {
				if len(rows) != 1 {
					t.Fatalf("rows = %d, want the one too-narrow line: %q", len(rows), plain)
				}
				want := termtext.Fit("too narrow", rowWidth)
				if got := ansi.Strip(rows[0]); got != want {
					t.Fatalf("too-narrow line = %q, want %q", got, want)
				}
				if strings.Contains(plain, "hi") {
					t.Fatalf("transcript still drawn below the minimum: %q", plain)
				}
				return
			}
			if strings.Contains(plain, "too narrow") {
				t.Fatalf("too-narrow line shown at content width %d: %q", contentWidth, plain)
			}
			if !strings.Contains(plain, "hi") {
				t.Fatalf("message missing at content width %d: %q", contentWidth, plain)
			}
			for _, row := range rows {
				if got := lipgloss.Width(row); got != rowWidth {
					t.Fatalf("painted width = %d, want %d: %q", got, rowWidth, ansi.Strip(row))
				}
			}
		})
	}
}

// layoutWithContentWidth builds an unframed chat pane whose message content
// width is contentWidth. A row of 12 or more spends 2 cells on the gutter, so
// the pane is that much wider than the content.
func layoutWithContentWidth(contentWidth int) (shellLayout, int) {
	rowWidth := contentWidth
	if contentWidth >= 12 {
		rowWidth = contentWidth + 2
	}
	return shellLayout{
		width:     rowWidth,
		chatWidth: rowWidth,
		chat: paneGeometry{
			height:        8,
			contentHeight: 8,
		},
	}, rowWidth
}
