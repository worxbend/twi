package app

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestViewEmitsAndDisablesOSC8HyperlinksByConfig(t *testing.T) {
	const targetURL = "https://example.com/docs/terminal/hyperlinks/osc8-wrapping?mode=strict"
	msg := twitch.ChatMessage{
		ID:          "link-1",
		Channel:     "example",
		AuthorLogin: "viewer",
		DisplayName: "Viewer",
		Timestamp:   time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC),
		Type:        twitch.MessageTypeChat,
		Text:        "read " + targetURL + " now",
	}

	enabledView := renderHyperlinkView(t, true, msg)
	disabledView := renderHyperlinkView(t, false, msg)

	if ansi.Strip(enabledView) != ansi.Strip(disabledView) {
		t.Fatalf("visible frame differs between hyperlinks on and off")
	}
	if strings.Contains(disabledView, "\x1b]8;") {
		t.Fatalf("hyperlinks=false emitted OSC 8 in View:\n%q", disabledView)
	}

	openSeq := "\x1b]8;;" + targetURL + "\x1b\\"
	closeSeq := "\x1b]8;;\x1b\\"
	linkedLines := 0
	for i, line := range strings.Split(enabledView, "\n") {
		if got := ansi.StringWidth(line); got != 64 {
			t.Errorf("line %d width = %d, want 64", i, got)
		}
		opens := strings.Count(line, openSeq)
		closes := strings.Count(line, closeSeq)
		if opens != closes {
			t.Errorf("line %d has unbalanced OSC 8 (opens=%d, closes=%d): %q", i, opens, closes, line)
		}
		if opens > 0 {
			linkedLines++
		}
	}
	if linkedLines < 2 {
		t.Fatalf("expected wrapped URL to emit OSC 8 on at least 2 lines, got %d", linkedLines)
	}
}

func renderHyperlinkView(t *testing.T, hyperlinks bool, msg twitch.ChatMessage) string {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.Hyperlinks = hyperlinks
	clock := &appFakeClock{now: msg.Timestamp}
	h := newMockHarness(t, "example", cfg, clock)
	h.resize(64, 18)
	harnessSeedSettled(h, []twitch.ChatMessage{msg})
	return harnessDraw(h).Content
}
