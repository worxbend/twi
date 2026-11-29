package app

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
)

// TestChatTimestampsAdvanceWithAnimationOff covers the shell with no frame
// clock: animation off never ticks it, so the shell must still give the
// renderer a time to date messages from. Otherwise the row cache keeps
// serving the first relative timestamp a message was drawn with.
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
		time.Sleep(2 * time.Minute)
		if row := chatRowWith(t, h.chatRows(), "hello there"); !strings.Contains(row, "2m ") {
			t.Fatalf("row two minutes later = %q, want the relative timestamp \"2m\"", row)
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
